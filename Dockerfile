FROM docker.io/library/golang:1.23-bookworm

COPY ./main.go ./go.mod ./go.sum ./

ENTRYPOINT ["go", "run", "main.go"]
