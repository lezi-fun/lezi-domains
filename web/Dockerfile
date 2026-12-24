FROM node:24-alpine AS build
WORKDIR /app
ARG NPM_REGISTRY=https://registry.npmjs.org/
ARG FEOK_API_ORIGIN=http://app:8000
ENV NEXT_TELEMETRY_DISABLED=1 FEOK_API_ORIGIN=${FEOK_API_ORIGIN}
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund --registry=$NPM_REGISTRY
COPY . .
RUN npm run build

FROM node:24-alpine
WORKDIR /app
ENV NODE_ENV=production NEXT_TELEMETRY_DISABLED=1 PORT=3001 HOSTNAME=0.0.0.0
COPY --from=build --chown=node:node /app/.next/standalone ./
COPY --from=build --chown=node:node /app/.next/static ./.next/static
COPY --from=build --chown=node:node /app/public ./public
USER node
EXPOSE 3001
CMD ["node", "server.js"]
