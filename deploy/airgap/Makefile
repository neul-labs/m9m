# Air-gapped bundle for m9m (see api-neullabs-com/contracts/deploy.md).
#
#   make airgap-bundle                      # pulls and saves images (needs docker + helm)
#   make airgap-bundle DRY_RUN=1            # packages everything except the image tarballs
#   make airgap-bundle VERSION=0.2.1 LMSTORE_CHART=../../../goodput-dev/lmstore/deploy/helm/lmql
#
# Output: dist/m9m-airgap-$(VERSION).tar.gz containing
#   images/*.tar  images.txt  charts/*.tgz  install.sh  values-airgap.yaml
#   LICENSE-KEY.txt (placeholder: the licence key is supplied separately)
#   VERSION  SHA256SUMS

SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c

ROOT        := $(abspath ../..)
CHART_DIR   := $(ROOT)/deploy/helm/m9m
APP_VERSION := $(shell awk '/^appVersion:/{gsub(/"/,"",$$2);print $$2}' $(CHART_DIR)/Chart.yaml)
VERSION     ?= $(shell git -C $(ROOT) describe --tags --abbrev=0 2>/dev/null | sed 's/^v//')
ifeq ($(strip $(VERSION)),)
VERSION     := $(APP_VERSION)
endif

M9M_IMAGE      ?= ghcr.io/neul-labs/m9m:$(VERSION)
LMSTORE_IMAGE  ?= ghcr.io/goodput-dev/lmstore:latest
POSTGRES_IMAGE ?= docker.io/library/postgres:16-alpine
# Platform to pull and save. A bundle holds one architecture.
PLATFORM       ?= linux/amd64
# Optional path to the LMStore chart; packaged into charts/ when set.
LMSTORE_CHART  ?=
DRY_RUN        ?= 0

DIST   := $(CURDIR)/dist
NAME   := m9m-airgap-$(VERSION)
STAGE  := $(DIST)/$(NAME)
BUNDLE := $(DIST)/$(NAME).tar.gz

# <name>=<image ref>; images/<name>.tar in the bundle
IMAGES := m9m=$(M9M_IMAGE) lmstore=$(LMSTORE_IMAGE) postgres=$(POSTGRES_IMAGE)

.PHONY: airgap-bundle stage images charts clean
airgap-bundle: $(BUNDLE)
	@echo "Bundle: $(BUNDLE)"

$(BUNDLE): stage images charts
	cd $(STAGE) && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS
	tar -C $(DIST) -czf $@ $(NAME)

stage:
	test -n "$(NAME)" && cd $(CURDIR) && rm -rf "dist/$(NAME)" "dist/$(NAME).tar.gz"
	mkdir -p $(STAGE)/images $(STAGE)/charts
	install -m 0755 install.sh $(STAGE)/install.sh
	install -m 0644 values-airgap.yaml $(STAGE)/values-airgap.yaml
	install -m 0644 LICENSE-KEY.txt $(STAGE)/LICENSE-KEY.txt
	echo "$(VERSION)" > $(STAGE)/VERSION
	: > $(STAGE)/images.txt
	for pair in $(IMAGES); do \
	  echo "$${pair%%=*} $${pair#*=}" >> $(STAGE)/images.txt; \
	done

images: stage
ifeq ($(DRY_RUN),1)
	@echo "DRY_RUN=1: not pulling or saving:"; sed 's/^/  /' $(STAGE)/images.txt
	echo "DRY RUN: no images were saved. Rebuild without DRY_RUN=1." > $(STAGE)/images/DRY-RUN.txt
else
	while read -r name ref; do \
	  echo "pull and save $$ref -> images/$$name.tar"; \
	  docker pull --platform $(PLATFORM) "$$ref"; \
	  docker save -o "$(STAGE)/images/$$name.tar" "$$ref"; \
	done < $(STAGE)/images.txt
endif

charts: stage
	helm lint $(CHART_DIR) >/dev/null
	helm package $(CHART_DIR) --app-version $(VERSION) -d $(STAGE)/charts
ifneq ($(strip $(LMSTORE_CHART)),)
	helm package $(LMSTORE_CHART) -d $(STAGE)/charts
endif

clean:
	cd $(CURDIR) && rm -rf dist
