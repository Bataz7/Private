FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/clanbot ./cmd/clanbot && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/clanbot /app/clanbot
COPY --from=build --chown=nonroot:nonroot /out/data /app/data
ENV DB_PATH=/app/data/clans.db
VOLUME ["/app/data"]
ENTRYPOINT ["/app/clanbot"]
