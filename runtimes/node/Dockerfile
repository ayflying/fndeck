FROM node:22-alpine

WORKDIR /app

# 预装高频依赖，减少 90% 迷你项目额外装包等待，禁用第三方包安装脚本并切换非 root 最小权限运行
COPY package.json /app/package.json
RUN npm install --omit=dev --no-audit --no-fund --ignore-scripts

COPY bootstrap.mjs /app/bootstrap.mjs
RUN addgroup -g 10001 -S fndeck && \
    adduser -u 10001 -S -G fndeck -h /tmp fndeck && \
    chown -R 10001:10001 /app

ENV PORT=8080 \
    HOME=/tmp \
    NODE_PATH=/app/deps/node_modules:/app/node_modules \
    FNDECK_ENTRY_POINT=index.js

USER 10001:10001

EXPOSE 8080

CMD ["node", "/app/bootstrap.mjs"]
