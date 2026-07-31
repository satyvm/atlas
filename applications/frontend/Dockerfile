FROM nginx:1.29.8-alpine3.23
RUN chown -R nginx:nginx /var/cache/nginx /var/log/nginx && \
    touch /tmp/nginx.pid && chown nginx:nginx /tmp/nginx.pid
COPY nginx.conf /etc/nginx/nginx.conf
COPY html/ /usr/share/nginx/html/
USER nginx
EXPOSE 80
HEALTHCHECK --interval=5s --timeout=3s --retries=5 CMD ["wget", "--quiet", "--tries=1", "--spider", "http://127.0.0.1/nginx-health"]
