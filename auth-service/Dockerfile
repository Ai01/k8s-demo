# Build stage
FROM golang:1.25-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/auth-service .

# Runtime stage
FROM alpine:3.20
RUN adduser -D -u 10001 app
COPY --from=builder /out/auth-service /app/auth-service
USER 10001
EXPOSE 8081
ENTRYPOINT ["/app/auth-service"]
