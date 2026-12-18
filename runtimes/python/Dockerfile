FROM python:3.12-slim

WORKDIR /app

# 预装高频 Web 与 AI 客户端库，满足常见迷你项目免装包秒级启动
COPY requirements.txt /app/requirements.txt
RUN pip install --no-cache-dir -r /app/requirements.txt

COPY bootstrap.py /app/bootstrap.py

ENV PORT=8080 \
    PYTHONPATH=/app/deps/site-packages:/app/code \
    FNDECK_ENTRY_POINT=main.py \
    PYTHONUNBUFFERED=1

EXPOSE 8080

CMD ["python", "/app/bootstrap.py"]
