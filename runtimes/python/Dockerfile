FROM python:3.12-slim

WORKDIR /app

# 预装高频 Web 与 AI 客户端库，满足常见迷你项目免装包秒级启动
ARG PIP_INDEX_URL=
COPY requirements.txt /app/requirements.txt
RUN if [ -n "$PIP_INDEX_URL" ]; then \
      pip install --no-cache-dir -i "$PIP_INDEX_URL" -r /app/requirements.txt; \
    else \
      pip install --no-cache-dir -r /app/requirements.txt; \
    fi

COPY bootstrap.py /app/bootstrap.py

ENV PORT=8080 \
    PYTHONPATH=/app/deps/site-packages:/app/code \
    FNDECK_ENTRY_POINT=main.py \
    PYTHONUNBUFFERED=1

EXPOSE 8080

CMD ["python", "/app/bootstrap.py"]
