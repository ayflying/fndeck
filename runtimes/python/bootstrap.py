"""fndeck Python 通用热加载运行时启动入口。

拒绝私有函数签名，原生自动识别并兼容以下主流 Python 云函数与 Web 标准：
1. ASGI 标准（FastAPI / Starlette / Litestar）：导出 `app`
2. WSGI 标准（Flask / Bottle / Django）：导出 `app` 或 `application`（自动通过 a2wsgi 适配）
3. AWS Lambda / 阿里云 FC / 腾讯云 SCF 标准：导出 `handler(event, context)` 或 `main_handler(event, context)`
4. Google Cloud Functions 风格：导出 `main(request)`
"""

import base64
import hashlib
import importlib.util
import inspect
import json
import os
import sys
import tarfile
import urllib.request
import uuid
from pathlib import Path

import uvicorn
from a2wsgi import WSGIMiddleware
from fastapi import FastAPI, Request, Response
from fastapi.responses import JSONResponse


def prepare_code_dir() -> Path:
    custom = os.environ.get("FNDECK_CODE_DIR", "").strip()
    if custom and Path(custom).exists():
        return Path(custom)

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


def _is_wsgi_app(obj) -> bool:
    """判断是否为标准 WSGI 应用（如 Flask），排除协程 ASGI 可调用对象。"""
    if not callable(obj):
        return False
    if hasattr(obj, "wsgi_app"):  # Flask 实例特征
        return True
    if inspect.iscoroutinefunction(obj) or inspect.iscoroutinefunction(getattr(obj, "__call__", None)):
        return False
    try:
        sig = inspect.signature(obj)
        return len(sig.parameters) == 2
    except (ValueError, TypeError):
        return False


def _wrap_event_handler(event_fn):
    wrapper = FastAPI()

    @wrapper.get("/__health")
    async def _health():
        return {"ok": True, "adapter": "event"}

    @wrapper.api_route("/{full_path:path}", methods=["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD"])
    async def _dispatch(request: Request, full_path: str):
        raw_body = await request.body()
        event = {
            "version": "2.0",
            "httpMethod": request.method,
            "path": request.url.path,
            "rawPath": request.url.path,
            "rawQueryString": request.url.query,
            "headers": dict(request.headers),
            "queryStringParameters": dict(request.query_params),
            "body": raw_body.decode("utf-8", errors="replace") if raw_body else "",
            "isBase64Encoded": False,
            "requestContext": {
                "http": {
                    "method": request.method,
                    "path": request.url.path,
                }
            },
        }
        context = {
            "request_id": str(uuid.uuid4()),
            "function_name": os.environ.get("FNDECK_APP_ID", "fndeck-fn"),
            "release_id": os.environ.get("FNDECK_RELEASE_ID", ""),
        }
        result = event_fn(event, context)
        if inspect.isawaitable(result):
            result = await result

        if isinstance(result, dict) and "statusCode" in result:
            status_code = int(result.get("statusCode", 200))
            headers = result.get("headers") or {}
            body = result.get("body", "")
            if result.get("isBase64Encoded") and isinstance(body, str):
                return Response(content=base64.b64decode(body), status_code=status_code, headers=headers)
            if isinstance(body, (dict, list)):
                return JSONResponse(content=body, status_code=status_code, headers=headers)
            return Response(content=str(body), status_code=status_code, headers=headers)

        if isinstance(result, (dict, list)):
            return JSONResponse(content=result)
        return Response(content=str(result if result is not None else ""))

    return wrapper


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

    # 1. 标准 ASGI / WSGI 应用（FastAPI / Starlette / Flask）
    web_app = getattr(module, "app", None) or getattr(module, "application", None)
    if web_app is not None:
        wrapper = FastAPI()
        if _is_wsgi_app(web_app):
            @wrapper.get("/__health")
            async def _health_wsgi():
                return {"ok": True, "adapter": "wsgi"}

            wrapper.mount("/", WSGIMiddleware(web_app))
            return wrapper

        @wrapper.get("/__health")
        async def _health_asgi():
            return {"ok": True, "adapter": "asgi"}

        wrapper.mount("/", web_app)
        return wrapper

    # 2. AWS Lambda / 阿里云 FC / 腾讯云 SCF Event Handler
    for fn_name in ("handler", "main_handler"):
        fn = getattr(module, fn_name, None)
        if callable(fn):
            return _wrap_event_handler(fn)

    # 3. Google Cloud Functions 风格：def main(request)
    main_fn = getattr(module, "main", None)
    if callable(main_fn):
        wrapper = FastAPI()

        @wrapper.get("/__health")
        async def _health_gcf():
            return {"ok": True, "adapter": "gcf"}

        @wrapper.api_route("/{full_path:path}", methods=["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"])
        async def _dispatch_gcf(request: Request, full_path: str):
            res = main_fn(request)
            if inspect.isawaitable(res):
                res = await res
            if isinstance(res, (dict, list)):
                return JSONResponse(content=res)
            if isinstance(res, Response):
                return res
            return Response(content=str(res if res is not None else ""))

        return wrapper

    raise RuntimeError(
        "未识别到标准云函数导出：请导出 FastAPI/Flask 的 app、AWS Lambda/SCF 的 handler(event, context)/main_handler(event, context) 或 main(request)"
    )


if __name__ == "__main__":
    code_root = prepare_code_dir()
    asgi_app = load_asgi_app(code_root)
    port = int(os.environ.get("PORT", "8080"))
    print(f"[fndeck-python] 运行时已就绪，监听 :{port}", flush=True)
    uvicorn.run(asgi_app, host="0.0.0.0", port=port, log_level="info")
