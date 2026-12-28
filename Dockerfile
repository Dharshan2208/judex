FROM golang:1.25-alpine3.21 AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /bin/api ./cmd/api
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /bin/worker ./cmd/worker

FROM alpine:3.21 AS worker

WORKDIR /app
COPY --from=builder /bin/worker /bin/worker

CMD ["/bin/worker"]

FROM alpine:3.21 AS api

WORKDIR /app
COPY --from=builder /bin/api /bin/api

USER 65532:65532

CMD ["/bin/api"]
