#!/usr/bin/env bash
# 构建 HopHome。用法：./build.sh linux | windows
# linux：用系统自带的 libaom、libvpx（Debian/Ubuntu：golang gcc libaom-dev libvpx-dev libx11-dev libxext-dev libxtst-dev libxfixes-dev libxdamage-dev libxrandr-dev）
# windows：在 Linux 上交叉编译。第一次会从官方源码编译 libaom 和 libvpx，之后复用 deps/（还需要 cmake make nasm git curl g++-mingw-w64-x86-64-posix）
set -euo pipefail
cd "$(dirname "$0")"; ROOT=$PWD; J=$(nproc); V=$(git describe --tags --always --dirty 2>/dev/null || echo dev)
AOM=3.14.1; AOM_SUM=44bf90dbd23e734d50e70a8c41c285193922938bd0d3bc2ee56764d181d55ef5
VPX=v1.17.0; VPX_REV=6df3ec34557879fff673706f4a1d9fbd0f3a6f0e
deps() {
  [ -f deps/windows/lib/libaom.a ] && [ -f deps/windows/lib/libvpx.a ] && return
  mkdir -p deps/src; cd deps/src
  [ -f aom.tar.gz ] || curl -fsSL -o aom.tar.gz https://storage.googleapis.com/aom-releases/libaom-$AOM.tar.gz
  echo "$AOM_SUM  aom.tar.gz" | sha256sum -c -; tar xzf aom.tar.gz
  [ -d vpx ] || git clone -q --depth 1 -b $VPX https://github.com/webmproject/libvpx vpx
  [ "$(git -C vpx rev-parse HEAD)" = $VPX_REV ] || { echo "libvpx 的版本对不上"; exit 1; }
  rm -rf ba bv; mkdir bv
  cmake -S libaom-$AOM -B ba -DCMAKE_BUILD_TYPE=Release -DCONFIG_AV1_DECODER=0 -DENABLE_TESTS=0 -DENABLE_EXAMPLES=0 -DENABLE_TOOLS=0 -DENABLE_DOCS=0 -DCONFIG_AV1_HIGHBITDEPTH=0 -DCONFIG_WEBM_IO=0 -DBUILD_SHARED_LIBS=0 -DCMAKE_TOOLCHAIN_FILE="$PWD/libaom-$AOM/cmake/toolchains/x86_64-mingw-gcc.cmake" -DCMAKE_INSTALL_PREFIX="$ROOT/deps/windows" >/dev/null
  make -C ba -j"$J" install >/dev/null
  (cd bv && CROSS=x86_64-w64-mingw32- ../vpx/configure --target=x86_64-win64-gcc --prefix="$ROOT/deps/windows" --disable-vp8 --disable-vp9-decoder --disable-examples --disable-tools --disable-docs --disable-unit-tests --enable-realtime-only --enable-static --disable-shared --disable-webm-io --enable-pic >/dev/null && make -j"$J" install >/dev/null)
  cd "$ROOT"
}
mkdir -p dist
case "${1:-linux}" in
  linux) CGO_ENABLED=1 go build -trimpath -ldflags "-s -w -X main.Version=$V" -o dist/hophome ./cmd/hophome;;
  windows) deps; CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC=x86_64-w64-mingw32-gcc-posix CXX=x86_64-w64-mingw32-g++-posix CGO_CFLAGS="-O2 -I$ROOT/deps/windows/include" CGO_LDFLAGS="-L$ROOT/deps/windows/lib" go build -trimpath -ldflags "-s -w -X main.Version=$V" -o dist/hophome.exe ./cmd/hophome;;
  *) echo "用法：./build.sh linux | windows"; exit 1;;
esac
ls -l dist
