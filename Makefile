# OPENwebKTV 构建目标（默认关闭 cgo，生成静态 Go 可执行文件）
.PHONY: build test vet clean
CGO_ENABLED ?= 0

build:
	CGO_ENABLED=$(CGO_ENABLED) go build -trimpath -o owk .

test:
	CGO_ENABLED=$(CGO_ENABLED) go test ./...

vet:
	CGO_ENABLED=$(CGO_ENABLED) go vet ./...

clean:
	rm -f owk
