FROM golang:1.22-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/nfl-splitboard .

FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app
COPY --from=build /out/nfl-splitboard .

ENV SPLITS_ADDR=:8080
ENV SPLITS_DATA=/app/data/splits.json

EXPOSE 8080

CMD ["./nfl-splitboard", "-refresh", "15m"]
