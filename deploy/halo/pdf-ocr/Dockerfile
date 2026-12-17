FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /pdf-ocr .

FROM build AS test-binary
RUN CGO_ENABLED=0 go test -c -o /pdf-ocr-test .

FROM alpine:3.24 AS runtime
RUN apk add --no-cache ca-certificates poppler-utils poppler-data
COPY --from=build /pdf-ocr /usr/local/bin/pdf-ocr
ENV LC_ALL=C HOME=/tmp
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/pdf-ocr"]

FROM runtime AS test
COPY --from=test-binary /pdf-ocr-test /pdf-ocr-test
RUN ["/pdf-ocr-test", "-test.v"]

FROM runtime AS production
