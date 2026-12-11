#!/bin/bash
set -euo pipefail

if [[ $# -ne 5 ]]; then
    echo 'Usage: bash build_release.sh ORT_TGZ SPIREADVISOR_SOURCE FP32_GRAPHS_DIR MOD_ZIP OUTPUT.app' >&2
    exit 2
fi
if [[ "$(uname -s)" != Darwin || "$(uname -m)" != arm64 ]]; then
    echo 'Build on an Apple Silicon Mac.' >&2
    exit 2
fi
root="$(cd -- "$(dirname -- "$0")" && pwd)"
src="$root/SpireNative-Game-Preview"
upstream="$(cd -- "$2" && pwd)"
graphs="$(cd -- "$3" && pwd)"
python3 -B "$src/upstream_release.py" "$upstream"
printf '%s  %s\n' b678fc3c2354c771fea4fba420edeccfba205140088334df801e7fc40e83a57a "$1" | shasum -a 256 -c -
work="$(mktemp -d "${TMPDIR:-/tmp}/spirenative-build.XXXXXX")"
trap 'rm -rf -- "$work"' EXIT
tar -xzf "$1" -C "$work"
ort="$work/onnxruntime-osx-arm64-1.20.1"
runtime="$work/runtime"
mkdir -p "$runtime/lib" "$runtime/vocab"
cp "$ort/lib/libonnxruntime.1.20.1.dylib" "$runtime/lib/"
cp "$ort/LICENSE" "$runtime/LICENSE-ONNX-Runtime.txt"
cp "$ort/ThirdPartyNotices.txt" "$runtime/ThirdPartyNotices-ONNX-Runtime.txt"
cp "$(go env GOROOT)/LICENSE" "$runtime/LICENSE-Go.txt"
cp "$upstream/LICENSE" "$runtime/LICENSE-SpireAdvisor.txt"
cp "$root/SpireNative-OBS/LICENSE-SpireNet.txt" "$runtime/"
cp "$upstream/vocab/vocab.json" "$upstream/vocab/removal-ratings.json" "$runtime/vocab/"
cp "$src/mac-launcher/selftest.obs" "$runtime/"

models=(ironclad silent defect regent necrobinder fool)
model_assets=()
for model in "${models[@]}"; do
    model_assets+=("$model-fp32.onnx")
done
if compgen -G "$graphs/*-small-fp32.onnx" >/dev/null || compgen -G "$graphs/*-fp32.weights" >/dev/null; then
    for model in "${models[@]}"; do
        model_assets+=("$model-small-fp32.onnx" "$model-fp32.weights")
    done
fi
for asset in "${model_assets[@]}"; do
    cp "$graphs/$asset" "$runtime/"
done

export MACOSX_DEPLOYMENT_TARGET=13.3
cc -std=c11 -O2 -c "$root/SpireNative-OBS/token_core_v9.c" -o "$work/token_core.o"
c++ -std=c++17 -O2 "$src/raw_pilot.cpp" "$src/collate_one.cpp" "$work/token_core.o" \
    -I"$ort/include" "$runtime/lib/libonnxruntime.1.20.1.dylib" -Wl,-rpath,@loader_path/lib -o "$runtime/raw_pilot"
CGO_ENABLED=0 go build -trimpath -buildvcs=false -o "$runtime/game_pilot" "$src"/*.go
"$runtime/raw_pilot" "$runtime/ironclad-fp32.onnx" "$runtime/selftest.obs"
(
    cd -- "$runtime"
    shasum -a 256 game_pilot raw_pilot "${model_assets[@]}" lib/libonnxruntime.1.20.1.dylib \
        selftest.obs vocab/vocab.json vocab/removal-ratings.json | sed 's@  \./@  @' > SHA256SUMS
)
bash "$root/SpireNative-OneClick/build_app.sh" "$runtime" "$4" "$5"
