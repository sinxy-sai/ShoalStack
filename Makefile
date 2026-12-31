.PHONY: all test stack demo integration linux
MINNOW ?= ../MinnowVM
REEF ?= ../ReefVirt
export MINNOW REEF

all: web/dist/app.js
	go build -o bin/shoalstack .
	go build -o bin/shoal-router ./cmd/shoal-router

web/dist/app.js: web/src/*.ts web/tsconfig.json package-lock.json package.json
	npm ci --ignore-scripts --no-audit --no-fund
	npm run build

test: web/dist/app.js
	go test -race ./...
	go vet ./...

stack: all
	$(MAKE) -C "$(MINNOW)" all
	$(MAKE) -C "$(REEF)" all
demo: stack
	./scripts/stack.sh demo
integration: stack
	./scripts/stack.sh test
linux:
	./scripts/linux.sh

.PHONY: recovery quorum
recovery: stack
	SHOAL_RECOVERY_TEST=1 MINNOWVM="$(abspath $(MINNOW))/build/minnowvm" IMAGES="$(abspath $(MINNOW))/build" go test -race -count=1 -run '^TestColdRecovery$$' -v .
quorum: web/dist/app.js
	@command -v etcd >/dev/null
	SHOAL_TEST_ETCD_BINARY=etcd go test -race -count=1 -run '^TestEtcdQuorum$$' -v .

.PHONY: encrypted-recovery
encrypted-recovery:
	@command -v restic >/dev/null
	SHOAL_TEST_RESTIC=1 $(MAKE) recovery
