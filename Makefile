# Shortcuts for building and checking the app.
# Locally every command runs inside Docker. On CI (no Docker wrapper) use: make <target> RUN=
# App parameters (APP_NAME, APP_ID, APP_URL, APP_VERSION_NAME, APP_VERSION_CODE) are read from the
# environment, so:  APP_URL=https://example.com make dev

# The containers run as this user, so that they can write the checkout. Bash does not export these by itself.
export UID := $(shell id -u)
export GID := $(shell id -g)

RUN    ?= docker compose run --rm dev
GRADLE  = $(RUN) ./gradlew
# The agent has its own image. CI uses the tools of the runner: make <target> RUN= AGENT_RUN="cd agent &&"
AGENT_RUN ?= docker compose run --rm agent
# The documentation has its own image too. CI installs tools/docs/requirements.txt instead: make <target> DOCS_RUN=
DOCS_RUN  ?= docker compose run --rm docs
DOCS_PORT ?= 8000

# The debug APK is copied to $(DIST)/<app-name>-<version>-<YYYYMMDDHHmm>.apk (name from APP_NAME, then app.properties).
ifndef STAMP
STAMP := $(shell date +%Y%m%d%H%M)
endif
DIST        ?= dist
# Dev builds: versionName is <version>-<stamp> (stamp: YYYYMMDDHHmm). The version is APP_VERSION_NAME (environment,
# then app.properties, then the latest CHANGELOG.md release).
# versionCode is the yyMMddHH part of the stamp, because the full stamp does not fit Android's 32-bit
# versionCode. Release builds are not affected.
H           := \#
DEV_BASE     = $(or $(APP_VERSION_NAME),$(call prop,APP_VERSION_NAME),$(shell sed -n 's/^$(H)$(H) \[\([0-9][^]]*\)\].*/\1/p' CHANGELOG.md | head -n1),0.1.0)
DEV_NAME     = $(DEV_BASE)-$(STAMP)
DEV_CODE     = $(shell printf '%s' '$(STAMP)' | cut -c3-10)
DEV_VERSION  = -PAPP_VERSION_CODE=$(DEV_CODE) -PAPP_VERSION_NAME="$(DEV_NAME)"
prop  = $(shell sed -n 's/^$(1)=//p' app.properties)
# Apostrophes are dropped first: they would end the shell quoting.
slug  = $(shell printf '%s' '$(subst ',,$(1))' | sed 's/[^A-Za-z0-9]\+/-/g; s/^-//; s/-$$//' | tr 'A-Z' 'a-z')
app_name = $(or $(APP_NAME),$(call prop,APP_NAME),app)
apk = $(DIST)/$(call slug,$(app_name))-$(DEV_NAME).apk
copy_apk = mkdir -p $(DIST) && cp app/build/outputs/apk/debug/app-debug.apk "$(apk)" && echo "-> $(apk)"

.DEFAULT_GOAL := help
.PHONY: help image check test lint agent agent-test docs docs-serve docs-release dev debug install release adb-devices push-image clean shell

help: ## List the available targets
	@grep -E '^[a-zA-Z0-9_-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-12s %s\n", $$1, $$2}'

image: ## Build the Docker dev image (once, and after Dockerfile changes)
	docker compose build

check: agent-test ## Standard check: unit tests of the agent and the app, and lint
	$(GRADLE) :core:test testDebugUnitTest lint

agent: ## Build the agent that the app installs in Termux
	$(AGENT_RUN) ./build.sh "$(DEV_BASE)"

agent-test: ## Tests of the agent, also end to end
	$(AGENT_RUN) ./test.sh

test: ## Unit tests of the app only
	$(GRADLE) :core:test testDebugUnitTest

lint: ## Android lint only
	$(GRADLE) lint

# The site is named after the app.
docs docs-serve docs-release: export APP_NAME := $(app_name)

docs: ## Build the documentation site into build/docs-site, failing on broken links
	$(DOCS_RUN) mkdocs build --strict

docs-serve: ## Browse the documentation at http://127.0.0.1:8000, reloading on changes
	$(DOCS_RUN) mkdocs serve --dev-addr 127.0.0.1:$(DOCS_PORT)

docs-release: ## Publish the documentation of a release to gh-pages (CI does this): make docs-release VERSION=1.2.3
	$(DOCS_RUN) ./tools/docs/release.sh "$(VERSION)"

dev: agent ## Build the debug APK into dist/ as <app>-<version>-<YYYYMMDDHHmm>.apk
	$(GRADLE) $(DEV_VERSION) assembleDebug
	$(call copy_apk)

debug: dev ## Alias of dev

install: agent ## Build and install the debug APK on a device/emulator
	$(GRADLE) $(DEV_VERSION) assembleDebug installDebug

# The version of a release is APP_VERSION_NAME or the latest release in CHANGELOG.md, with the code that CI would give it.
release: agent ## Build the signed release APK and AAB (needs signing, see README)
	code="$${APP_VERSION_CODE:-$$(./tools/version-code.sh '$(DEV_BASE)')}" && \
	  $(GRADLE) -PAPP_VERSION_NAME='$(DEV_BASE)' -PAPP_VERSION_CODE="$$code" assembleRelease bundleRelease

adb-devices: ## List devices seen by adb inside the container
	$(RUN) adb devices

push-image: export PHONE := $(PHONE)
push-image: ## Send an image to the app over adb: make push-image FILE=image.tar.gz CODE=<code from the app>
	@test -f "$(FILE)" || { echo "FILE is missing"; exit 1; }
	docker compose run --rm -e ANDROID_SERIAL -e PHONE -v "$(abspath $(FILE)):/tmp/image:ro" dev ./tools/push-image.sh /tmp/image "$(CODE)"

clean: ## Remove build outputs (and the APKs in dist/)
	$(GRADLE) clean
	rm -f $(DIST)/*.apk

shell: ## Open a shell in the dev container
	$(RUN) bash
