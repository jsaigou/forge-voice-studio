# syntax=docker/dockerfile:1
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/voice-studio ./cmd/voice-studio

FROM alpine:3.21
RUN apk add --no-cache ffmpeg ca-certificates tzdata
COPY --from=build /out/voice-studio /usr/local/bin/voice-studio
EXPOSE 8090
VOLUME ["/data"]
ENTRYPOINT ["voice-studio"]
CMD ["-listen", ":8090", "-data", "/data"]
