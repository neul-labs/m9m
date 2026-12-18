#!/usr/bin/env bash
# Install m9m from an air-gapped bundle.
#
#   ./install.sh --registry registry.internal:5000 \
#       --oidc-issuer https://login.internal --oidc-audience m9m \
#       [--license ./LICENSE-KEY] [--namespace m9m] [--release m9m] \
#       [--postgres-secret m9m-db]   # Secret with key `url`; else bundled Postgres
#       [--otel-endpoint http://m9m-lmstore.m9m:4317] [--skip-push] [--dry-run] \
#       [-- extra helm args...]
#
# Steps:
#   1. docker load each images/*.tar, retag it to <registry>/<repo>:<tag>, push.
#   2. Create the licence Secret if a licence file is given.
#   3. helm upgrade --install the m9m chart (and LMStore if its chart is in
#      charts/) with image.registry=<registry> and values-airgap.yaml, which
#      sets NEUL_OFFLINE=1.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REGISTRY="" NAMESPACE="m9m" RELEASE="m9m" LICENSE="" PG_SECRET=""
OIDC_ISSUER="" OIDC_AUDIENCE="" OTEL_ENDPOINT="" SKIP_PUSH=0 DRY_RUN=0
EXTRA=()

usage() { sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'; exit "${1:-0}"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --registry) REGISTRY="$2"; shift 2 ;;
    --namespace) NAMESPACE="$2"; shift 2 ;;
    --release) RELEASE="$2"; shift 2 ;;
    --license) LICENSE="$2"; shift 2 ;;
    --postgres-secret) PG_SECRET="$2"; shift 2 ;;
    --oidc-issuer) OIDC_ISSUER="$2"; shift 2 ;;
    --oidc-audience) OIDC_AUDIENCE="$2"; shift 2 ;;
    --otel-endpoint) OTEL_ENDPOINT="$2"; shift 2 ;;
    --skip-push) SKIP_PUSH=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage 0 ;;
    --) shift; EXTRA=("$@"); break ;;
    *) echo "unknown argument: $1" >&2; usage 1 ;;
  esac
done

[ -n "$REGISTRY" ] || { echo "--registry is required" >&2; usage 1; }
REGISTRY="${REGISTRY%/}"
if [ -z "$LICENSE" ] && [ -f "$HERE/LICENSE-KEY" ]; then LICENSE="$HERE/LICENSE-KEY"; fi

run() { echo "+ $*"; if [ "$DRY_RUN" != 1 ]; then "$@"; fi; }

# 1. Images. images.txt lines: "<name> <source ref>".
declare -A TAG
while read -r name ref; do
  [ -n "$name" ] || continue
  TAG[$name]="${ref##*:}"
  target="$REGISTRY/${ref##*/}"   # keep the last path element (repo:tag)
  [ "$SKIP_PUSH" = 1 ] && continue
  tarball="$HERE/images/$name.tar"
  if [ ! -f "$tarball" ]; then
    echo "missing $tarball (was the bundle built with DRY_RUN=1?)" >&2
    if [ "$DRY_RUN" = 1 ]; then continue; fi
    exit 1
  fi
  run docker load -i "$tarball"
  run docker tag "$ref" "$target"
  run docker push "$target"
done < "$HERE/images.txt"

if [ "$DRY_RUN" = 1 ]; then
  echo "+ kubectl create namespace $NAMESPACE (if missing)"
elif ! kubectl get namespace "$NAMESPACE" >/dev/null 2>&1; then
  kubectl create namespace "$NAMESPACE"
fi

HELM_ARGS=(
  --namespace "$NAMESPACE"
  -f "$HERE/values-airgap.yaml"
  --set "image.registry=$REGISTRY"
  --set "image.tag=${TAG[m9m]}"
  --set "postgres.image.registry=$REGISTRY"
  --set "postgres.image.tag=${TAG[postgres]}"
)

# 2. Licence.
if [ -n "$LICENSE" ]; then
  echo "+ kubectl -n $NAMESPACE apply secret $RELEASE-license (from $LICENSE)"
  if [ "$DRY_RUN" != 1 ]; then
    kubectl -n "$NAMESPACE" create secret generic "$RELEASE-license" \
      --from-file=license="$LICENSE" --dry-run=client -o yaml | kubectl apply -f -
  fi
  HELM_ARGS+=(--set "license.existingSecret=$RELEASE-license")
else
  echo "note: no licence key given (--license or ./LICENSE-KEY); installing without one" >&2
fi

if [ -n "$PG_SECRET" ]; then
  HELM_ARGS+=(--set "postgres.existingSecret=$PG_SECRET")
else
  HELM_ARGS+=(--set "postgres.bundled=true")
fi
if [ -n "$OIDC_ISSUER" ]; then HELM_ARGS+=(--set "auth.oidc.issuer=$OIDC_ISSUER"); fi
if [ -n "$OIDC_AUDIENCE" ]; then HELM_ARGS+=(--set "auth.oidc.audience=$OIDC_AUDIENCE"); fi

# 3. Charts. LMStore first, if its chart is in the bundle.
LMSTORE_CHART="$(find "$HERE/charts" -maxdepth 1 \( -name 'lmql-*.tgz' -o -name 'lmstore-*.tgz' \) | head -1)"
if [ -n "$LMSTORE_CHART" ]; then
  run helm upgrade --install "$RELEASE-lmstore" "$LMSTORE_CHART" --namespace "$NAMESPACE" \
    --set "image.repository=$REGISTRY/lmstore" --set "image.tag=${TAG[lmstore]}"
  if [ -z "$OTEL_ENDPOINT" ]; then
    echo "note: LMStore installed; pass --otel-endpoint to send m9m traces to it" >&2
  fi
fi
if [ -n "$OTEL_ENDPOINT" ]; then HELM_ARGS+=(--set "otel.endpoint=$OTEL_ENDPOINT"); fi

M9M_CHART="$(find "$HERE/charts" -maxdepth 1 -name 'm9m-*.tgz' | head -1)"
[ -n "$M9M_CHART" ] || { echo "no m9m chart in $HERE/charts" >&2; exit 1; }
run helm upgrade --install "$RELEASE" "$M9M_CHART" "${HELM_ARGS[@]}" ${EXTRA[@]+"${EXTRA[@]}"}
