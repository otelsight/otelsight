# The otelsight image, built by goreleaser (dockers_v2): it copies each
# platform's binary into $TARGETPLATFORM/ of the build context.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/otelsight /usr/local/bin/otelsight
USER nonroot:nonroot
# otelsight record: OTLP/gRPC, OTLP/HTTP, admin (GET /health, POST /stop).
EXPOSE 4317 4318 4320
ENTRYPOINT ["/usr/local/bin/otelsight"]
