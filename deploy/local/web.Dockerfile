# Local-only image: the production web build served by nginx on port 80.
FROM node:20-alpine AS builder
WORKDIR /web
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm run build

FROM nginx:1.29-alpine
COPY --from=builder /web/dist /usr/share/nginx/html
COPY security-headers.conf /etc/nginx/security-headers.conf
COPY nginx.local.conf /etc/nginx/conf.d/default.conf
