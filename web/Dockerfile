# Frontend: build the React app, serve it with nginx and proxy /api + /ws to the backend.
FROM node:20-alpine AS build
WORKDIR /app/web
COPY package*.json ./
RUN npm ci
COPY . .
# vite outDir is ../dist → /app/dist
RUN npm run build

# unprivileged variant: runs as uid 101 and listens on 8080
FROM nginxinc/nginx-unprivileged:1.27-alpine
# the entrypoint renders /etc/nginx/templates/*.template with these variables
ENV KUBETIDE_BACKEND=http://backend:8080 \
    NGINX_ENTRYPOINT_LOCAL_RESOLVERS=1
USER root
RUN rm -f /etc/nginx/conf.d/default.conf
USER 101
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 8080
