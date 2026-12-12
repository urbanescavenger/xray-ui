FROM python:3.11-alpine

LABEL org.opencontainers.image.title="xiaoyuzhou-rss" \
      org.opencontainers.image.description="小宇宙免登录公开页 -> RSS + gPodder sync" \
      org.opencontainers.image.source="https://github.com/urbanescavenger/xray-ui"

WORKDIR /app

COPY app.py xyz.py feeds.py webclient.py ./

ENV PYTHONUNBUFFERED=1 \
    XYZ_MODE=web \
    DATA_DIR=/data \
    PORT=8090

RUN mkdir -p /data

EXPOSE 8090

CMD ["python", "-u", "/app/app.py"]
