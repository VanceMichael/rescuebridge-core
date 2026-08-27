FROM golang:1.26.1-bookworm
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -o /usr/local/bin/rescuebridge ./cmd/server
RUN mkdir -p /data
EXPOSE 8080
ENV RESCUEBRIDGE_ADDR=:8080 RESCUEBRIDGE_DB_PATH=/data/rescuebridge.db
HEALTHCHECK --interval=5s --timeout=2s --start-period=5s --retries=10 CMD bash -c 'exec 3<>/dev/tcp/127.0.0.1/8080; printf "GET /healthz HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n" >&3; grep -q "200 OK" <&3'
ENTRYPOINT ["/usr/local/bin/rescuebridge"]
