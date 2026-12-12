FROM ubuntu:latest

WORKDIR /app

COPY ./bin/api-server .
COPY ./configs/prod.yaml ./config/config.yaml

EXPOSE 8080

USER 65534:65534

CMD [ "./api-server", "-c", "./config/config.yaml" ]

