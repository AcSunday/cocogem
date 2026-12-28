.PHONY: setup dev test probe-cli probe-isolation build contract check-contract e2e verify-redesign security release notices site-build site-preview desktop-setup desktop-dev desktop-build

setup:
	cd web && npm ci

contract:
	go run ./cmd/contract
	cd web && npm run generate

check-contract: contract
	git diff --exit-code -- api/openapi.yaml web/src/api/schema.ts

probe-cli:
	COCOGEM_CHECK_INSTALLED_CLAUDE=1 COCOGEM_CHECK_INSTALLED_CODEX=1 COCOGEM_CHECK_INSTALLED_AGY=1 COCOGEM_CHECK_INSTALLED_PI=1 COCOGEM_CHECK_INSTALLED_OPENCODE=1 go test -run 'TestInstalled(Claude|Codex|Agy|Pi|OpenCode)' -v ./internal/adapter/...

probe-isolation:
	COCOGEM_CHECK_INSTALLED_ISOLATION=1 go test -run TestInstalledIsolationProbes -v ./internal/adapter

test:
	node --test scripts/*.test.mjs
	test -z "$$(gofmt -l $$(find cmd internal skills -type f -name '*.go'))"
	go vet ./...
	go test -race -shuffle=on -timeout=20m ./...
	cd web && npm run lint && npm run typecheck && npm test

build:
	cd web && npm run build
	rm -rf dist/web
	mkdir -p dist/web
	go build -trimpath -o dist/cocogem-server ./cmd/cocogem-server
	cp -R web/dist/. dist/web/

dev: build
	node scripts/dev.mjs

e2e: build
	node --test scripts/dev.test.mjs
	go run ./cmd/smoke
	cd web && npm run test:e2e

# First-question, durable task, global permissions and future-root budget
# journey against an isolated production server using a real configured CLI.
verify-redesign:
	node scripts/verify-redesign.mjs

security:
	go run ./cmd/checksecrets
	go tool govulncheck ./...
	cd web && npm audit --omit=dev

notices:
	node scripts/licenses.mjs

release: build notices
	go run ./cmd/release

site-build:
	node scripts/build-site.mjs

site-preview: site-build
	node scripts/serve-site.mjs

desktop-setup:
	cd desktop && npm ci

desktop-dev:
	cd desktop && npm run dev

desktop-build:
	cd desktop && npm run build:unsigned
