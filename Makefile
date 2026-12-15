GO      ?= go
TOFU    ?= tofu
NPM     ?= npm
COMPOSE ?= podman compose

# $(if ...) splits its arguments on every top-level comma, so a literal comma
# inside a then/else branch (e.g. "Name=x,Value=y") gets misparsed as an
# extra argument instead of staying part of the text — this defers the comma
# until after argument-splitting has already happened.
comma := ,

# On NixOS / is nearly full; redirect buildah temp files to /home.
export TMPDIR := $(HOME)/.tmp/buildah
$(shell mkdir -p $(TMPDIR))

TOFU_DIR := infra/opentofu/environments/dev
BOOTSTRAP_DIR := infra/opentofu/bootstrap
LAMBDA_DIR := $(TOFU_DIR)/.lambdas
LAMBDA_ZIP := $(LAMBDA_DIR)/webhook.zip
DASHBOARD_ZIP := $(LAMBDA_DIR)/dashboard-api.zip
NOTIFIER_ZIP := $(LAMBDA_DIR)/notifier.zip
IMPORTER_ZIP := $(LAMBDA_DIR)/payment-importer.zip
WORKER_ZIP := $(LAMBDA_DIR)/worker.zip

# Every Lambda links against the shared packages/, so any Go change can affect
# any zip. We over-approximate each zip's dependency set to all non-test Go
# sources plus the module files and let Make decide when a zip is stale — this
# is what removes the old "remember to rm the zips before apply" footgun.
GO_SOURCES := $(shell find apps packages -name '*.go' ! -name '*_test.go') go.mod go.sum

.PHONY: build test fmt fmt-check print-gofumpt-version lint \
        run-webhook run-api run-cli run-lambda \
        up down up-infra \
        cleanup \
        logs-webhook logs-api \
        seed seed-fiado seed-payments import-pagbank demo demo-ollama \
        web-dev \
        build-lambda-webhook build-lambda-dashboard-api build-lambda-notifier build-lambda-payment-importer build-lambda-worker build-lambdas clean-lambdas \
        tofu-fmt tofu-fmt-check tofu-init tofu-bootstrap tofu-bootstrap-plan tofu-bootstrap-adopt tofu-migrate-state gh-secrets \
        tofu-plan tofu-apply tofu-destroy

# ---------------------------------------------------------------------------
# Go
# ---------------------------------------------------------------------------
build:
	$(GO) build ./...

# ---------------------------------------------------------------------------
# Lambda zips (Go -> Linux/arm64 -> a single `bootstrap` inside the zip)
#
# Each zip lists $(GO_SOURCES) as a prerequisite, so `make build-lambdas` (and
# therefore tofu-plan/tofu-apply, which depend on it) rebuilds a zip whenever a
# Go source is newer than it — no more deleting zips by hand to force a fresh
# build. Builds are reproducible (-trimpath, -buildvcs=false, -s -w, CGO off, zeroed
# mtime, `zip -X`), so a rebuild that produces a byte-identical binary keeps the
# same source_code_hash and Tofu shows no diff for that Lambda.
#
# -buildvcs=false is load-bearing, not cosmetic: by default `go build` stamps
# vcs.revision/vcs.time/vcs.modified into every main package, so each commit (and
# merely having a dirty tree) changed all four binaries and Tofu redeployed all
# four Lambdas on every apply, no matter which app was touched. Nothing here
# reads debug.ReadBuildInfo, so the stamps only cost us false diffs.
#
# -ldflags="-s -w" drops the symbol table and DWARF debug info, about 30% of
# each binary, which is what a cold start and every apply upload pay for. It
# does not cost readable panics: Go's stack traces come from pclntab, which
# stays, so a Lambda panic still names its functions, files and lines. What is
# lost is attaching a debugger to the shipped binary, which nobody does.
#
# Staged in a per-Lambda .build dir (never the shared $(LAMBDA_DIR)) so parallel
# `make -j` runs don't fight over one `bootstrap` file.
#   $(1) = Lambda name (produces $(LAMBDA_DIR)/$(1).zip)
#   $(2) = Go package to compile
define build_lambda
@mkdir -p $(LAMBDA_DIR)/$(1).build
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -ldflags="-s -w" -o $(LAMBDA_DIR)/$(1).build/bootstrap $(2)
cd $(LAMBDA_DIR)/$(1).build && touch -d @0 bootstrap && rm -f ../$(1).zip && zip -X -q ../$(1).zip bootstrap
@rm -rf $(LAMBDA_DIR)/$(1).build
endef

$(LAMBDA_ZIP): $(GO_SOURCES)
	$(call build_lambda,webhook,./apps/webhook/cmd/lambda)

$(DASHBOARD_ZIP): $(GO_SOURCES)
	$(call build_lambda,dashboard-api,./apps/dashboard-api/cmd/lambda)

$(NOTIFIER_ZIP): $(GO_SOURCES)
	$(call build_lambda,notifier,./apps/notifier/cmd/lambda)

$(IMPORTER_ZIP): $(GO_SOURCES)
	$(call build_lambda,payment-importer,./apps/payment-importer/cmd/lambda)

$(WORKER_ZIP): $(GO_SOURCES)
	$(call build_lambda,worker,./apps/worker/cmd/lambda)

build-lambda-webhook: $(LAMBDA_ZIP)
build-lambda-dashboard-api: $(DASHBOARD_ZIP)
build-lambda-notifier: $(NOTIFIER_ZIP)
build-lambda-payment-importer: $(IMPORTER_ZIP)
build-lambda-worker: $(WORKER_ZIP)
build-lambdas: build-lambda-webhook build-lambda-dashboard-api build-lambda-notifier build-lambda-payment-importer build-lambda-worker

# Escape hatch only — the zips now rebuild themselves when Go sources change.
clean-lambdas:
	rm -rf $(LAMBDA_DIR)

# ---------------------------------------------------------------------------
# Test / fmt / lint
# ---------------------------------------------------------------------------
test:
	$(GO) test -coverprofile=coverage.out ./... && go tool cover -func=coverage.out | tail -1 && rm -f coverage.out

fmt:
	gofumpt -w .

# The version the devshell ships (flake.nix takes whatever nixpkgs has, so this
# tracks flake.lock rather than pinning it). CI installs exactly this one: a
# gate that disagrees with `make fmt` is worse than no gate, and the two
# gofumpt releases in play differ precisely in the reflow they would fight over.
GOFUMPT_VERSION ?= v0.11.0

# CI reads the pin from here rather than repeating it in ci.yml, so bumping the
# flake is one edit instead of two that silently disagree.
print-gofumpt-version:
	@echo $(GOFUMPT_VERSION)

fmt-check:
	@out=$$(gofumpt -l .); \
	if [ -n "$$out" ]; then \
	  echo "Fora do gofumpt (rode make fmt):"; echo "$$out"; exit 1; \
	fi

lint:
	golangci-lint run ./...

# ---------------------------------------------------------------------------
# Native Go run (dev, no Docker)
# ---------------------------------------------------------------------------
run-webhook:
	$(GO) run ./apps/webhook/cmd/local

run-api:
	$(GO) run ./apps/dashboard-api/cmd/local

run-cli:
	$(GO) run ./apps/cli/cmd/cli --help

run-lambda:
	$(GO) run ./apps/webhook/cmd/lambda

# ---------------------------------------------------------------------------
# Docker Compose — local stack
# ---------------------------------------------------------------------------
# COMPOSE_EXTRA lets demo-ollama layer the optional Ollama stack (ADR-012) on top
# of the base compose files without duplicating recipes.
COMPOSE_EXTRA ?=

# build-if-stale: only rebuild a service image if source files changed since last build.
# Usage: $(call build-if-stale,<service>,<files to hash...>)
# Tags image with content hash so subsequent runs skip the build.
define build-if-stale
	@HASH=$$(echo "$(2)" | tr ' ' '\n' | sort | xargs sha256sum 2>/dev/null | sha256sum | cut -d' ' -f1); \
	if podman image exists localhost/emerbot_$(1):$$HASH; then \
		echo "$(1): up to date"; \
	else \
		echo "$(1): building..."; \
		$(COMPOSE) build $(1); \
		podman tag localhost/emerbot_$(1) localhost/emerbot_$(1):$$HASH; \
	fi
endef

up:
	$(COMPOSE) $(COMPOSE_EXTRA) up --build -d

down:
	$(COMPOSE) $(COMPOSE_EXTRA) down

cleanup:
	$(COMPOSE) $(COMPOSE_EXTRA) down -v

up-infra:
	$(COMPOSE) up --build dynamodb-local dynamodb-admin dynamodb-init

logs-webhook:
	$(COMPOSE) logs -f webhook

logs-api:
	$(COMPOSE) logs -f dashboard-api

# ---------------------------------------------------------------------------
# Demo seed
# ---------------------------------------------------------------------------
seed:
	AWS_ACCESS_KEY_ID=local AWS_SECRET_ACCESS_KEY=local AWS_REGION=us-east-1 \
	$(GO) run ./scripts/seed \
		--endpoint http://localhost:8000 \
		--table emerbot-local-financial-entries \
		--months 12

# Fills the caderninho (ADR-027). Separate from `seed` because it is a separate
# system: it writes no financial entry, so no metric on the dashboard moves.
seed-fiado:
	AWS_ACCESS_KEY_ID=local AWS_SECRET_ACCESS_KEY=local AWS_REGION=us-east-1 \
	$(GO) run ./scripts/seed-fiado \
		--endpoint http://localhost:8000 \
		--table emerbot-local-financial-entries

# Imports the recorded PagBank scenarios into dynamodb-local so the Adquirentes
# page has data. -rebase moves the (2024-dated) scenarios into the current month,
# since the page opens on the current month and would otherwise look broken.
#
# Each scenario gets its own -date: an import replaces exactly its own
# (provider, source day), and two scenarios happen to share a newest business
# date, so without distinct source days one would silently replace the other.
CENARIOS_DIR ?= cenarios
seed-payments:
	@i=1; for dir in "$(CENARIOS_DIR)"/*/; do \
	  [ -d "$$dir" ] || continue; \
	  AWS_ACCESS_KEY_ID=local AWS_SECRET_ACCESS_KEY=local AWS_REGION=us-east-1 \
	  DYNAMODB_ENDPOINT=http://localhost:8000 \
	  FINANCIAL_ENTRIES_TABLE=emerbot-local-financial-entries \
	  $(GO) run ./scripts/pagbank-import \
	    -dir "$$dir" \
	    -target dynamodb \
	    -rebase "$$(date +%Y-%m)" \
	    -date "$$(date +%Y-%m)-0$$i" || exit 1; \
	  i=$$((i+1)); \
	done

# Imports a directory of real PagBank EDI responses into the deployed stack by
# uploading the assembled envelope to S3, where the ObjectCreated event runs the
# payment-importer Lambda. Same script and same import code as seed-payments —
# only the transport differs.
#
#   make import-pagbank DIR=~/extracts/2026-07-23
IMPORT_BUCKET ?= emerbot-dev-payment-imports
import-pagbank:
	@test -n "$(DIR)" || { echo "usage: make import-pagbank DIR=<dir with EDI responses>"; exit 1; }
	$(GO) run ./scripts/pagbank-import -dir "$(DIR)" -target "s3://$(IMPORT_BUCKET)"

demo:
	$(call build-if-stale,webhook,$(shell find apps/webhook packages -name '*.go' | sort | tr '\n' ' ') go.mod go.sum apps/webhook/Dockerfile.local)
	$(call build-if-stale,dashboard-api,$(shell find apps/dashboard-api packages -name '*.go' | sort | tr '\n' ' ') go.mod go.sum apps/dashboard-api/Dockerfile.local)
	$(call build-if-stale,wa-simulator,docker/wa-simulator/main.go docker/wa-simulator/go.mod docker/wa-simulator/Dockerfile)
	$(call build-if-stale,web,apps/web/package.json apps/web/package-lock.json apps/web/Dockerfile.dev)
	$(COMPOSE) $(COMPOSE_EXTRA) up -d
	@echo "Waiting for dashboard-api to be healthy..."
	@until wget -qO- http://localhost:8081/health > /dev/null 2>&1; do sleep 2; done
	@echo ""
	@echo "Demo ready!"
	@echo "   Dashboard:       http://localhost:5173"
	@echo "   WhatsApp sim:    http://localhost:9000"
	@echo "   DynamoDB admin:  http://localhost:8001"
	@echo "   Login:           demo@user.com / fake123"

# Same as `demo`, but layers the local Ollama LLM (ADR-012) so natural-language
# chat hits a real open-source model instead of the StaticClient. First run pulls
# ~5GB and CPU inference is slow. Override the model with OLLAMA_MODEL=qwen2.5:7b.
# Tear down with: make down COMPOSE_EXTRA="-f docker-compose.yml -f docker-compose.ollama.yml"
demo-ollama:
	$(MAKE) demo COMPOSE_EXTRA="-f docker-compose.yml -f docker-compose.ollama.yml"

# ---------------------------------------------------------------------------
# Users (dashboard auth)
# ---------------------------------------------------------------------------
# Create one user in the deployed Cognito user pool. Password is generated and
# printed once unless PASSWORD is supplied. PHONE (E.164, e.g. +5511999999999)
# is required — it's the number the dashboard uses for WhatsApp alerts (see
# packages/domain/notifications.go) and the pool's schema rejects users
# without one.
#   make create-user EMAIL=someone@example.com PHONE=+5511999999999 [NAME="Someone"] [PASSWORD=...]
create-user:
	@test -n "$(EMAIL)" || { echo "EMAIL is required: make create-user EMAIL=you@example.com PHONE=+5511999999999"; exit 1; }
	@test -n "$(PHONE)" || { echo "PHONE is required: make create-user EMAIL=you@example.com PHONE=+5511999999999"; exit 1; }
	eval "$$(aws configure export-credentials --format env)" && \
	POOL_ID=$$($(TOFU) -chdir=$(TOFU_DIR) output -raw cognito_user_pool_id) && \
	PASSWORD="$(if $(PASSWORD),$(PASSWORD),$$(openssl rand -base64 12))" && \
	aws cognito-idp admin-create-user --user-pool-id "$$POOL_ID" --username "$(EMAIL)" \
		--user-attributes Name=email,Value="$(EMAIL)" Name=email_verified,Value=true Name=phone_number,Value="$(PHONE)" $(if $(NAME),Name=name$(comma)Value="$(NAME)") \
		--message-action SUPPRESS && \
	aws cognito-idp admin-set-user-password --user-pool-id "$$POOL_ID" --username "$(EMAIL)" \
		--password "$$PASSWORD" --permanent && \
	echo "Created user $(EMAIL) — password: $$PASSWORD"

# ---------------------------------------------------------------------------
# Frontend
# ---------------------------------------------------------------------------
web-dev:
	$(NPM) --prefix apps/web run dev

# ---------------------------------------------------------------------------
# OpenTofu
# ---------------------------------------------------------------------------
tofu-fmt:
	$(TOFU) fmt -recursive infra

tofu-fmt-check:
	$(TOFU) fmt -check -recursive infra

TF_VAR_webhook_secret              ?= $(WEBHOOK_SECRET)
export TF_VAR_webhook_secret
TF_VAR_webhook_secret_value        ?= $(WEBHOOK_VERIFY_TOKEN)
export TF_VAR_webhook_secret_value
TF_VAR_gemini_api_key_value        ?= $(GEMINI_API_KEY)
export TF_VAR_gemini_api_key_value
TF_VAR_cloudflare_account_id       ?= $(CLOUDFLARE_ACCOUNT_ID)
export TF_VAR_cloudflare_account_id
TF_VAR_meta_graph_api_token_value  ?= $(META_GRAPH_API_TOKEN)
export TF_VAR_meta_graph_api_token_value
TF_VAR_whatsapp_phone_number_id    ?= $(WHATSAPP_PHONE_NUMBER_ID)
export TF_VAR_whatsapp_phone_number_id
TF_VAR_cloudflare_zone_id          ?= $(CLOUDFLARE_ZONE_ID)
export TF_VAR_cloudflare_zone_id
TF_VAR_budget_alert_email          ?= $(BUDGET_ALERT_EMAIL)
export TF_VAR_budget_alert_email

tofu-init: build-lambdas
	$(TOFU) -chdir=$(TOFU_DIR) init

# Creates the S3 state bucket, the GitHub OIDC provider and the deploy role
# itself, with your local admin AWS creds. Genuinely one-time per account:
# what CI is ALLOWED to do lives in environments/dev/deploy_role.tf and ships
# with the normal deploy, so day-to-day permission changes never come back here.
# See docs/deploy.md.
tofu-bootstrap:
	eval "$$(aws configure export-credentials --format env)" && \
	$(TOFU) -chdir=$(BOOTSTRAP_DIR) init && \
	$(TOFU) -chdir=$(BOOTSTRAP_DIR) apply

# Read-only: does the live account still match what this module says?
tofu-bootstrap-plan:
	eval "$$(aws configure export-credentials --format env)" && \
	$(TOFU) -chdir=$(BOOTSTRAP_DIR) init && \
	$(TOFU) -chdir=$(BOOTSTRAP_DIR) plan

# Recovery for the case tofu-bootstrap-plan exposes as "9 to add, 0 to destroy":
# this module keeps LOCAL state and .gitignore's it, so any machine that did not
# personally run tofu-bootstrap sees an empty state and plans to create
# resources that already exist in the account. Applying that plan collides
# (EntityAlreadyExists) instead of converging. Adopt the live resources into the
# local state first, then plan again.
#
# The role's permission policy is NOT in the list: environments/dev owns it now.
#
# Only writes infra/opentofu/bootstrap/terraform.tfstate — it changes nothing in
# AWS. Re-runnable: anything already in state just reports and is skipped.
BOOTSTRAP_BUCKET ?= emerbot-dev-tofu-state
BOOTSTRAP_ROLE   ?= emerbot-dev-deploy
tofu-bootstrap-adopt:
	eval "$$(aws configure export-credentials --format env)" && \
	acct=$$(aws sts get-caller-identity --query Account --output text) && \
	$(TOFU) -chdir=$(BOOTSTRAP_DIR) init && \
	for pair in \
	  "aws_s3_bucket.state=$(BOOTSTRAP_BUCKET)" \
	  "aws_s3_bucket_versioning.state=$(BOOTSTRAP_BUCKET)" \
	  "aws_s3_bucket_server_side_encryption_configuration.state=$(BOOTSTRAP_BUCKET)" \
	  "aws_s3_bucket_lifecycle_configuration.state=$(BOOTSTRAP_BUCKET)" \
	  "aws_s3_bucket_public_access_block.state=$(BOOTSTRAP_BUCKET)" \
	  "aws_s3_bucket_policy.state=$(BOOTSTRAP_BUCKET)" \
	  "aws_iam_openid_connect_provider.github[0]=arn:aws:iam::$$acct:oidc-provider/token.actions.githubusercontent.com" \
	  "aws_iam_role.deploy=$(BOOTSTRAP_ROLE)" \
	; do \
	  addr=$${pair%%=*}; id=$${pair#*=}; \
	  $(TOFU) -chdir=$(BOOTSTRAP_DIR) import "$$addr" "$$id" || \
	    echo ">> pulando $$addr (já no state, ou ausente na conta)"; \
	done

# One-time: push the existing local terraform.tfstate up to the S3 backend
# (run after tofu-bootstrap, the first time you switch to remote state).
tofu-migrate-state:
	eval "$$(aws configure export-credentials --format env)" && \
	$(TOFU) -chdir=$(TOFU_DIR) init -migrate-state

# Copy the deploy secrets from your local env into GitHub Actions (needs `gh`).
# Load your values first, e.g.:  set -a && . ./.env && set +a
gh-secrets:
	./scripts/gh-secrets.sh

tofu-plan: build-lambdas
	eval "$$(aws configure export-credentials --format env)" && \
	$(TOFU) -chdir=$(TOFU_DIR) plan

tofu-apply: build-lambdas
	eval "$$(aws configure export-credentials --format env)" && \
	$(TOFU) -chdir=$(TOFU_DIR) apply

tofu-destroy:
	eval "$$(aws configure export-credentials --format env)" && \
	$(TOFU) -chdir=$(TOFU_DIR) destroy
