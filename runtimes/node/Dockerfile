FROM node:22-alpine

WORKDIR /app

# 预装高频依赖，减少 90% 迷你项目额外装包等待
COPY package.json /app/package.json
RUN npm install --omit=dev --no-audit --no-fund

COPY bootstrap.mjs /app/bootstrap.mjs

ENV PORT=8080 \
    NODE_PATH=/app/deps/node_modules:/app/node_modules \
    FNDECK_ENTRY_POINT=index.js

EXPOSE 8080

CMD ["node", "/app/bootstrap.mjs"]
