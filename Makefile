.DEFAULT_GOAL := build
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GO ?= go
TEST_IMAGE ?= runbox:ci
EXE := $(shell $(GO) env GOEXE)
BINARY := bin/runboxd$(EXE)
CLI_BINARY := bin/runbox$(EXE)
EXEC_BINARY := bin/runbox-exec$(EXE)

.PHONY: help build package test test-race test-integration test-sdk-integration test-storage test-cluster test-policy test-soak evaluate admin-build test-admin fuzz vet fmt fmt-check check run \
	docker docker-full docker-minimal docker-toolbox sdk-test sdk-python-test sdk-node-test website-build clean

help:
	@echo "Build     build   package   admin-build   website-build"
	@echo "Develop   run (anonymous, local only)   fmt   clean (preserves .runbox)"
	@echo "Check     check   check-project   test   test-race   vet   coverage   sdk-test"
	@echo "Images    docker-minimal   docker-toolbox   docker-full"
	@echo "Docker    test-integration   test-admin   test-sdk-integration   test-cluster"
	@echo "          test-policy   test-storage   test-soak   evaluate"
	@echo "Example   make test-integration TEST_IMAGE=runbox:ci-minimal TEST_VARIANT=minimal"

admin-build:
	npm --prefix admin ci
	npm --prefix admin run build

test-admin:
	npm --prefix admin run format:check
	npm --prefix admin test
	TEST_IMAGE=$(TEST_IMAGE) python tests/integration/test_admin.py

build: admin-build
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BINARY) ./cmd/runboxd
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(CLI_BINARY) ./cmd/runbox
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(EXEC_BINARY) ./cmd/runbox-exec

package: admin-build
	$(GO) run ./scripts/pkgbuild --version $(VERSION) --out dist/packages

test:
	$(GO) test ./...
	cd sdk/go && $(GO) test ./...

test-race:
	$(GO) test -race ./...
	cd sdk/go && $(GO) test -race ./...

test-integration:
	docker run --rm -i --network none --read-only --tmpfs /tmp:rw,exec,nosuid,size=128m \
		--cap-drop ALL --cap-add CHOWN --cap-add FOWNER --cap-add SETUID --cap-add SETGID \
		--cap-add DAC_OVERRIDE --cap-add KILL --security-opt no-new-privileges:true \
		-e RUNBOX_TEST_VARIANT=$(TEST_VARIANT) --entrypoint /usr/local/bin/tini \
		$(TEST_IMAGE) -- python3 - < tests/integration/test_runbox.py

test-storage:
	TEST_IMAGE=$(TEST_IMAGE) python tests/integration/test_shared.py
	TEST_IMAGE=$(TEST_IMAGE) python tests/integration/test_storage.py

SOAK_SECONDS ?= 45
evaluate:
	python evaluations/local.py --image "$(TEST_IMAGE)"

test-soak:
	TEST_IMAGE=$(TEST_IMAGE) python tests/integration/soak.py --seconds $(SOAK_SECONDS)

test-policy:
	TEST_IMAGE=$(TEST_IMAGE) python tests/integration/test_policy.py

test-cluster:
	npm --prefix sdk/node run build
	PYTHONPATH=sdk/python/src RUNBOX_TEST_SDKS=1 TEST_IMAGE=$(TEST_IMAGE) python tests/integration/test_cluster.py

test-sdk-integration:
	npm --prefix sdk/node run build
	PYTHONPATH=sdk/python/src TEST_IMAGE=$(TEST_IMAGE) python tests/integration/test_sdks.py

fuzz:
	for name in FuzzNormalizeRel FuzzValidNamespace; do \
		(cd sdk/go && $(GO) test ./runbox -run=^$$ -fuzz=$$name -fuzztime=30s) || exit 1; \
	done

vet:
	$(GO) vet ./...
	cd sdk/go && $(GO) vet ./...

fmt:
	gofmt -w .

fmt-check:
	test -z "$$(gofmt -l .)"

.PHONY: coverage check-project
coverage:
	mkdir -p output
	$(GO) test -count=1 -coverpkg=./internal/...,./cmd/...,./admin -coverprofile=output/server.out ./...
	cd sdk/go && $(GO) test -count=1 -coverprofile=../../output/sdk.out ./...
	python scripts/summarize_go_coverage.py output/server.out output/sdk.out

check-project:
	python scripts/check_project.py
	python scripts/verify_release.py
	python -m unittest scripts.test_sync_gitee scripts.test_project
	ruff check sdk/python tests scripts examples evaluations

check: check-project fmt-check vet test-race

# Local development: no token, data under ./.runbox. Never expose this mode.
run: build
	RUNBOX_ADDR=127.0.0.1:8099 RUNBOX_ROOT=./.runbox RUNBOX_ALLOW_ANONYMOUS=1 ./$(BINARY)

docker: docker-full

docker-full:
	docker build -f deploy/docker/Dockerfile.full --build-arg VERSION=$(VERSION) -t runbox:$(VERSION) -t runbox:latest .

docker-minimal:
	docker build -f deploy/docker/Dockerfile.minimal --build-arg VERSION=$(VERSION) -t runbox:$(VERSION)-minimal -t runbox:latest-minimal .

docker-toolbox:
	docker build -f deploy/docker/Dockerfile.toolbox --build-arg VERSION=$(VERSION) -t runbox:$(VERSION)-toolbox -t runbox:latest-toolbox .

sdk-python-test:
	cd sdk/python && PYTHONPATH=src python -m unittest discover -s tests -v

sdk-node-test:
	cd sdk/node && npm ci && npm test

sdk-test: sdk-python-test sdk-node-test

website-build:
	cd website && npm ci && npm run build

# Keep local state, release backups and unrelated files in the output directories.
clean:
	rm -f bin/runbox bin/runboxd bin/runbox-exec bin/runbox.exe bin/runboxd.exe bin/runbox-exec.exe
	rm -f output/server.out output/sdk.out
	rm -rf dist/packages admin/assets/dist website/dist sdk/node/dist
