# 构建上下文为仓库根目录下的 runtimes/，直接复用 node/package.json 与 node/bootstrap.mjs 避免重复维护
FROM oven/bun:1-alpine

WORKDIR /app

# 预装高频依赖，减少 90% 迷你项目额外装包等待，禁用第三方包安装脚本并切换非 root 最小权限运行
COPY node/package.json /app/package.json
RUN bun install --production --ignore-scripts

COPY node/bootstrap.mjs /app/bootstrap.mjs
RUN addgroup -g 10001 -S fndeck && \
    adduser -u 10001 -S -G fndeck -h /tmp fndeck && \
    chown -R 10001:10001 /app

ENV PORT=8080 \
    HOME=/tmp \
    NODE_PATH=/app/deps/node_modules:/app/node_modules \
    FNDECK_ENTRY_POINT=index.ts

USER 10001:10001

EXPOSE 8080

CMD ["bun", "/app/bootstrap.mjs"]
