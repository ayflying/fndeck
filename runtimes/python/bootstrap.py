"""fndeck Python 通用热加载运行时启动入口。

支持：
1. Docker 挂载目录 (/app/code) 与 K3s Knative 启动拉取 (FNDECK_ARTIFACT_URL)；
2. 入口导出标准 ASGI app（FastAPI/Starlette）或极简函数 def handle(request)；
3. 内置 /__health 就绪探针。
"""

import hashlib
import importlib.util
import inspect
import os
import sys
import tarfile
import urllib.request
from pathlib import Path

import uvicorn
from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse


def prepare_code_dir() -> Path:
    mounted = Path("/app/code")
    if mounted.exists() and any(mounted.iterdir()):
        return mounted

    url = os.environ.get("FNDECK_ARTIFACT_URL", "").strip()
    if not url:
        raise RuntimeError("未检测到挂载代码目录且未配置 FNDECK_ARTIFACT_URL")

    target = Path("/tmp/fndeck-code")
    tar_path = Path("/tmp/fndeck-bundle.tar.gz")
    target.mkdir(parents=True, exist_ok=True)

    with urllib.request.urlopen(url, timeout=30) as resp:
        raw = resp.read()

    expected_sha = os.environ.get("FNDECK_ARTIFACT_SHA256", "").strip().lower()
    if expected_sha:
        actual = hashlib.sha256(raw).hexdigest()
        if actual != expected_sha:
            raise RuntimeError("代码包 SHA-256 校验失败")

    tar_path.write_bytes(raw)
    with tarfile.open(tar_path, "r:gz") as tf:
        tf.extractall(path=target, filter="data")
    return target


def load_asgi_app(code_dir: Path):
    sys.path.insert(0, str(code_dir))
    deps_dir = Path("/app/deps/site-packages")
    if deps_dir.exists():
        sys.path.insert(0, str(deps_dir))

    entry = os.environ.get("FNDECK_ENTRY_POINT", "main.py").strip() or "main.py"
    entry_path = code_dir / entry
    if not entry_path.exists():
        raise RuntimeError(f"未找到 Python 函数入口文件: {entry_path}")

    spec = importlib.util.spec_from_file_location("fndeck_user_entry", str(entry_path))
    if spec is None or spec.loader is None:
        raise RuntimeError(f"无法加载模块: {entry_path}")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)

    if hasattr(module, "app"):
        user_app = getattr(module, "app")
        wrapper = FastAPI()

        @wrapper.get("/__health")
        async def _health():
            return {"ok": True}

        wrapper.mount("/", user_app)
        return wrapper

    if hasattr(module, "handle") and callable(getattr(module, "handle")):
        handle_fn = getattr(module, "handle")
        wrapper = FastAPI()

        @wrapper.get("/__health")
        async def _health():
            return {"ok": True}

        @wrapper.api_route("/{full_path:path}", methods=["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"])
        async def _dispatch(request: Request, full_path: str):
            res = handle_fn(request)
            if inspect.isawaitable(res):
                res = await res
            if isinstance(res, (dict, list)):
                return JSONResponse(content=res)
            return res

        return wrapper

    raise RuntimeError("入口文件必须导出 ASGI 对象 app 或函数 handle(request)")


if __name__ == "__main__":
    code_root = prepare_code_dir()
    asgi_app = load_asgi_app(code_root)
    port = int(os.environ.get("PORT", "8080"))
    print(f"[fndeck-python] 运行时已就绪，监听 :{port}", flush=True)
    uvicorn.run(asgi_app, host="0.0.0.0", port=port, log_level="info")
