.PHONY: build test install uninstall doctor clean

export PATH := $(PATH):/usr/local/go/bin:/opt/homebrew/bin

build:
	./scripts/build.sh

test:
	go test -v -race ./...

install: build
	./dist/workbench setup --desktop --any-app

uninstall:
	./dist/workbench uninstall

doctor:
	./dist/workbench doctor

clean:
	rm -rf dist/workbench* dist/SHA256SUMS.txt
