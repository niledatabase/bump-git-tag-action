FROM docker.io/library/golang:1.23-bookworm

COPY ./main.go ./go.mod ./go.sum ./

RUN go build -o /go/bin/main main.go

ENTRYPOINT ["/go/bin/main"]
