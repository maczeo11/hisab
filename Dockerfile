FROM golang:1.26-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -o /hisab ./cmd/server

FROM alpine:3.19
RUN apk --no-cache add ca-certificates
COPY --from=build /hisab /hisab
COPY --from=build /app/web /web
COPY --from=build /app/web /app/web
EXPOSE 8080
CMD ["/hisab"]
