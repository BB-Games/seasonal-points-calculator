FROM golang AS build

COPY main.go go.mod go.sum /seasonal-points-calculator/

RUN cd /seasonal-points-calculator && \ 
	go mod download && \ 
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o seasonal-points-calculator -ldflags="-extldflags=-static"

FROM scratch
COPY --from=build /seasonal-points-calculator/seasonal-points-calculator .
COPY --from=build /etc/ssl/certs/ /etc/ssl/certs/

ENTRYPOINT ["./seasonal-points-calculator"]