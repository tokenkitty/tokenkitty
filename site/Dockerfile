# The documentation site as a small static-file server (M5.3).
#
#   docker build -t tokenkitty-site site
#   docker run --rm -p 8080:8080 tokenkitty-site
#
# Pass the public address at build time to get absolute social-preview links and a sitemap:
#
#   docker build --build-arg SITE_URL=https://docs.example.com -t tokenkitty-site site
#
# The context is this folder (site/). The image runs as a non-root user and listens on 8080.

FROM node:26-alpine@sha256:0b8e30cad39525bc7475b098af04fae90f37a981945a51bc129288087ec9129f AS build
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci
COPY . .
ARG SITE_URL=
ENV SITE_URL=$SITE_URL
# the build fails on a dead link between pages
RUN npm run build

FROM nginxinc/nginx-unprivileged:stable-alpine@sha256:f5116ed4606f3eb015dd4a8e28cb9b351476dc0ad4bc6e9f93b19cec130cdf03
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY security-headers.inc /etc/nginx/conf.d/security-headers.inc
COPY --from=build /src/.vitepress/dist /usr/share/nginx/html
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
