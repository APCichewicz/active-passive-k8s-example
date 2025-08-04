FROM --platform=linux/amd64 golang:latest AS builder
WORKDIR /app
COPY go.mod go.sum ./
COPY . .

# Explicitly set target architecture
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o main .

FROM --platform=linux/amd64 alpine:latest
RUN addgroup -g 1001 -S app && \
    adduser -S app -u 1001 -G app
RUN mkdir -p /app && chown app:app /app
USER app
WORKDIR /app
COPY --from=builder --chown=app:app /app/main .
CMD ["./main"]