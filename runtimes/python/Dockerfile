FROM python:3.12-slim

WORKDIR /app

# 预装高频 Web 与 AI 客户端库，满足常见迷你项目免装包秒级启动，并切换非 root 最小权限运行
ARG PIP_INDEX_URL=
COPY requirements.txt /app/requirements.txt
RUN if [ -n "$PIP_INDEX_URL" ]; then \
      pip install --no-cache-dir -i "$PIP_INDEX_URL" -r /app/requirements.txt; \
    else \
      pip install --no-cache-dir -r /app/requirements.txt; \
    fi

COPY bootstrap.py /app/bootstrap.py
RUN groupadd -g 10001 fndeck && \
    useradd -u 10001 -g 10001 -d /tmp -s /usr/sbin/nologin fndeck && \
    chown -R 10001:10001 /app

ENV PORT=8080 \
    HOME=/tmp \
    PYTHONPATH=/app/deps/site-packages:/app/code \
    FNDECK_ENTRY_POINT=main.py \
    PYTHONUNBUFFERED=1

USER 10001:10001

EXPOSE 8080

CMD ["python", "/app/bootstrap.py"]
