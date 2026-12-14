FROM ubuntu:latest

# Add ca-certificates for HTTPS support
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY ./bin/api-server .
COPY ./configs/prod.yaml ./config/config.yaml

EXPOSE 8080

USER 65534:65534

CMD [ "./api-server", "-c", "./config/config.yaml" ]

