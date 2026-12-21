# 构建上下文为仓库根目录下的 runtimes/，直接复用 node/package.json 与 node/bootstrap.mjs 避免重复维护
FROM oven/bun:1-alpine

WORKDIR /app

# 预装高频依赖，减少 90% 迷你项目额外装包等待
COPY node/package.json /app/package.json
RUN bun install --production

COPY node/bootstrap.mjs /app/bootstrap.mjs

ENV PORT=8080 \
    NODE_PATH=/app/deps/node_modules:/app/node_modules \
    FNDECK_ENTRY_POINT=index.ts

EXPOSE 8080

CMD ["bun", "/app/bootstrap.mjs"]
