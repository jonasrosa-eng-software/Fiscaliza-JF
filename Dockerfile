FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/api ./cmd/api && \
    CGO_ENABLED=0 go build -trimpath -o /out/coletor ./cmd/coletor

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/api /out/coletor /app/
USER nonroot
EXPOSE 8080
ENTRYPOINT []
CMD ["/app/api"]
