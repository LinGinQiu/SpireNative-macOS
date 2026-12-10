#!/bin/bash
set -euo pipefail

if [[ $# -ne 6 ]]; then
    echo 'Usage: bash build_windows.sh ZIG ORT_WIN_X64_ZIP SPIREADVISOR_SOURCE FP32_GRAPHS_DIR MOD_ZIP OUTPUT_DIR' >&2
    exit 2
fi
zig="$(python3 -c 'import os, shutil, sys; print(os.path.realpath(shutil.which(sys.argv[1]) or sys.argv[1]))' "$1")"
ort_zip="$(cd -- "$(dirname -- "$2")" && pwd)/$(basename -- "$2")"
root="$(cd -- "$(dirname -- "$0")" && pwd)"
upstream="$(cd -- "$3" && pwd)"
graphs="$(cd -- "$4" && pwd)"
mod_zip="$(cd -- "$(dirname -- "$5")" && pwd)/$(basename -- "$5")"
output="$(cd -- "$(dirname -- "$6")" && pwd)/$(basename -- "$6")"
if [[ -e "$output" || -L "$output" ]]; then
    echo "Choose a new output directory: $output" >&2
    exit 2
fi
if [[ "$(git -C "$upstream" rev-parse HEAD)" != 66b1322b3075e1e424f16dd48362c735d384dc7e ]]; then
    echo 'Expected the pinned SpireAdvisor v1.8.0 checkout.' >&2
    exit 2
fi
printf '%s  %s\n' 78d447051e48bd2e1e778bba378bec4ece11191c9e538cf7b2c4a4565e8f5581 "$ort_zip" | shasum -a 256 -c -
work="$(mktemp -d "$(dirname -- "$output")/.spirenative-windows.XXXXXX")"
trap 'rm -rf -- "$work"' EXIT
unzip -q "$ort_zip" -d "$work"
ort="$work/onnxruntime-win-x64-1.20.1"
package="$work/SpireNative"
runtime="$package/Runtime"
src="$root/SpireNative-Game-Preview"
mkdir -p "$runtime/vocab"
cp "$ort/lib/onnxruntime.dll" "$ort/lib/onnxruntime_providers_shared.dll" "$runtime/"
cp "$ort/LICENSE" "$runtime/LICENSE-ONNX-Runtime.txt"
cp "$ort/ThirdPartyNotices.txt" "$runtime/ThirdPartyNotices-ONNX-Runtime.txt"
cp "$(go env GOROOT)/LICENSE" "$runtime/LICENSE-Go.txt"
cp "$root/SpireNative-OBS/LICENSE-SpireNet.txt" "$root/THIRD_PARTY_NOTICES.md" "$runtime/"
cp "$upstream/LICENSE" "$runtime/LICENSE-SpireAdvisor.txt"
cp "$root/LICENSE" "$package/LICENSE.txt"
cp "$root/SpireNative-Windows/README.txt" "$package/"
cp "$upstream/vocab/vocab.json" "$upstream/vocab/removal-ratings.json" "$runtime/vocab/"
cp "$src/mac-launcher/selftest.obs" "$runtime/"
cp "$root/SpireNative-Windows/THIRD_PARTY_NOTICES.txt" "$package/"
models=(ironclad silent defect regent necrobinder fool)
model_assets=()
for role in "${models[@]}"; do
    model_assets+=("$role-fp32.onnx")
done
if compgen -G "$graphs/*-small-fp32.onnx" >/dev/null || compgen -G "$graphs/*-fp32.weights" >/dev/null; then
    for role in "${models[@]}"; do
        model_assets+=("$role-small-fp32.onnx" "$role-fp32.weights")
    done
fi
for asset in "${model_assets[@]}"; do
    cp "$graphs/$asset" "$runtime/"
done
python3 -B "$root/SpireNative-OneClick/unpack_mod.py" "$mod_zip" "$package/Mod"

"$zig" cc -target x86_64-windows-gnu -std=c11 -O2 -c "$root/SpireNative-OBS/token_core_v9.c" -o "$work/token_core.o"
"$zig" c++ -target x86_64-windows-gnu -std=c++17 -O2 -static -municode -s \
    -I"$ort/include" "$src/raw_pilot.cpp" "$src/collate_one.cpp" "$work/token_core.o" "$ort/lib/onnxruntime.lib" \
    -o "$runtime/raw_pilot.exe"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" \
    -o "$runtime/game_pilot.exe" "$src"/*.go
(
    cd -- "$root/SpireNative-Windows"
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" \
        -o "$package/SpireNative.exe" .
    x_sys="$(go list -m -f '{{.Dir}}' golang.org/x/sys)"
    cp "$x_sys/LICENSE" "$runtime/LICENSE-Go-x-sys.txt"
)
zig_lib="$(dirname -- "$zig")/lib"
cp "$(dirname -- "$zig")/LICENSE" "$runtime/LICENSE-Zig.txt"
for library in libcxx libcxxabi libunwind; do
    cp "$zig_lib/$library/LICENSE.TXT" "$runtime/LICENSE-$library.txt"
done
cp "$zig_lib/libc/mingw/COPYING" "$runtime/LICENSE-MinGW-w64.txt"
(
    cd -- "$runtime"
    shasum -a 256 game_pilot.exe raw_pilot.exe onnxruntime.dll onnxruntime_providers_shared.dll \
        "${model_assets[@]}" selftest.obs vocab/vocab.json vocab/removal-ratings.json > SHA256SUMS
)
mv -n -- "$package" "$output"
if [[ -d "$package" ]]; then
    echo "Output path became occupied: $output" >&2
    exit 2
fi
printf 'Built %s\n' "$output"
