FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/api ./cmd/api && \
    CGO_ENABLED=0 go build -trimpath -o /out/coletor ./cmd/coletor && \
    CGO_ENABLED=0 go build -trimpath -o /out/ingestor ./cmd/ingestor

# Ingestor: precisa do pdftotext (poppler-utils), por isso não usa a imagem distroless.
# Alvo separado (docker build --target ingestor) para a API continuar mínima.
FROM debian:12-slim AS ingestor
RUN apt-get update && apt-get install -y --no-install-recommends poppler-utils ca-certificates \
    && rm -rf /var/lib/apt/lists/* && useradd --system --uid 10001 --no-create-home ingestor
COPY --from=build /out/ingestor /app/ingestor
USER ingestor
ENTRYPOINT ["/app/ingestor"]

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/api /out/coletor /app/
USER nonroot
EXPOSE 8080
ENTRYPOINT []
CMD ["/app/api"]
