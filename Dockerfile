FROM golang:alpine AS builder
WORKDIR /src
ENV GOTOOLCHAIN=auto
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/mirage ./cmd/mirage

FROM alpine:latest
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 mirage
COPY --from=builder /out/mirage /usr/local/bin/mirage
USER mirage
EXPOSE 8080
ENV PORT=8080 PUBLIC_MODE=true
ENTRYPOINT ["/usr/local/bin/mirage"]
CMD ["serve", "--public"]
