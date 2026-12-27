#!/usr/bin/env bash
# 构建 HopHome。用法：./build.sh linux | relay | windows | mac-arm64 | mac-amd64
# linux：用系统自带的编码库（Debian/Ubuntu：golang gcc pkg-config libaom-dev libvpx-dev libopus-dev libx11-dev libxext-dev libxtst-dev libxfixes-dev libxdamage-dev libxrandr-dev libpipewire-0.3-dev）
# relay：只有中继和名单工具，没有远程桌面，不需要任何编码库
# 其他：在 Linux 上交叉编译。第一次会从官方源码编译 libaom、libvpx 和 libopus，之后复用 deps/（需要 cmake make nasm git curl）
#   windows 还需要 g++-mingw-w64-x86-64-posix
#   mac 还需要 pip install ziglang==0.17.1，不需要 Mac 和 Xcode；用 ZIG="python3 -m ziglang" 指定怎么运行它
set -euo pipefail
cd "$(dirname "$0")"; ROOT=$PWD; J=${J:-$(nproc)}; V=${V:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}; ZIG=${ZIG:-python3 -m ziglang}
AOM=3.14.1; AOM_SUM=44bf90dbd23e734d50e70a8c41c285193922938bd0d3bc2ee56764d181d55ef5
VPX=v1.17.0; VPX_REV=6df3ec34557879fff673706f4a1d9fbd0f3a6f0e
OPUS=v1.5.2; OPUS_REV=ddbe48383984d56acd9e1ab6a090c54ca6b735a6
ld() { echo "-s -w -X main.Version=$V -X main.Asset=$1"; } # 文件名写进程序里，更新时据此下载同一种
AOMF="-DCMAKE_BUILD_TYPE=Release -DCONFIG_AV1_DECODER=0 -DENABLE_TESTS=0 -DENABLE_EXAMPLES=0 -DENABLE_TOOLS=0 -DENABLE_DOCS=0 -DCONFIG_AV1_HIGHBITDEPTH=0 -DCONFIG_WEBM_IO=0 -DBUILD_SHARED_LIBS=0"
OPUSF="-DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF -DOPUS_BUILD_PROGRAMS=OFF -DOPUS_BUILD_TESTING=OFF -DCMAKE_INSTALL_LIBDIR=lib"
VPXF="--disable-vp8 --disable-vp9-decoder --disable-examples --disable-tools --disable-docs --disable-unit-tests --enable-realtime-only --enable-static --disable-shared --disable-webm-io --enable-pic"

src() {
  mkdir -p deps/src; cd deps/src
  [ -f aom.tar.gz ] || curl -fsSL -o aom.tar.gz https://storage.googleapis.com/aom-releases/libaom-$AOM.tar.gz
  echo "$AOM_SUM  aom.tar.gz" | sha256sum -c --quiet -; [ -d libaom-$AOM ] || tar xzf aom.tar.gz
  [ -d vpx ] || git -c advice.detachedHead=false clone -q --depth 1 -b $VPX https://github.com/webmproject/libvpx vpx
  [ -d opus ] || git -c advice.detachedHead=false clone -q --depth 1 -b $OPUS https://github.com/xiph/opus opus
  [ "$(git -C vpx rev-parse HEAD)" = $VPX_REV ] && [ "$(git -C opus rev-parse HEAD)" = $OPUS_REV ] || { echo "源码的版本对不上"; exit 1; }
  cd "$ROOT"
}
have() { [ -f deps/$1/lib/libaom.a ] && [ -f deps/$1/lib/libvpx.a ] && [ -f deps/$1/lib/libopus.a ]; }
winlibs() {
  have windows && return; src; cd deps/src; rm -rf b?-win; mkdir bv-win; local D=$ROOT/deps/windows
  cmake -S opus -B bo-win $OPUSF -DCMAKE_SYSTEM_NAME=Windows -DCMAKE_SYSTEM_PROCESSOR=x86_64 -DCMAKE_C_COMPILER=x86_64-w64-mingw32-gcc-posix -DOPUS_STACK_PROTECTOR=OFF -DOPUS_FORTIFY_SOURCE=OFF -DCMAKE_INSTALL_PREFIX="$D" >/dev/null; make -C bo-win -j"$J" install >/dev/null
  cmake -S libaom-$AOM -B ba-win $AOMF -DCMAKE_TOOLCHAIN_FILE="$PWD/libaom-$AOM/cmake/toolchains/x86_64-mingw-gcc.cmake" -DCMAKE_INSTALL_PREFIX="$D" >/dev/null; make -C ba-win -j"$J" install >/dev/null
  (cd bv-win && CROSS=x86_64-w64-mingw32- ../vpx/configure --target=x86_64-win64-gcc --prefix="$D" $VPXF >/dev/null && make -j"$J" install >/dev/null)
  cd "$ROOT"
}
# 编译器外壳。开头把 -march=armv8.2-a+dotprod 换成 zig 认识的写法，不然视频编码库会少用好几组加速指令
march() { printf '#!/bin/sh\nn=$#; while [ $n -gt 0 ]; do a=$1; shift; n=$((n-1)); case "$a" in -march=armv*-a*) a=$(echo "$a" | sed "s/^-march=armv\\([0-9]\\)-a/-mcpu=generic+v\\1a/;s/^-march=armv\\([0-9]\\)\\.\\([0-9]\\)-a/-mcpu=generic+v\\1_\\2a/");; esac; set -- "$@" "$a"; done\n'; }
mactool() { # $1=arm64|amd64
  local d=$ROOT/deps/mactool t=aarch64 m=; [ $1 = amd64 ] && { t=x86_64; m=-mcpu=x86_64_v2; }; mkdir -p "$d"
  [ "$($ZIG version)" = 0.17.1 ] || { echo "需要 zig 0.17.1：pip install ziglang==0.17.1"; exit 1; }
  for x in cc c++; do (march; printf 'exec %s %s -target %s-macos.13.0 %s "$@"\n' "$ZIG" $x $t "$m") > "$d/$1-${x/c++/cxx}"; done
  printf '#!/bin/sh\nexec %s ar "$@"\n' "$ZIG" > "$d/ar"; printf '#!/bin/sh\nexec %s ranlib "$@"\n' "$ZIG" > "$d/ranlib"
  printf '#!/bin/sh\n# libvpx 只是去掉调试信息，直接复制\no=; i=; while [ $# -gt 0 ]; do case "$1" in -o) o=$2; shift;; -*) ;; *) i=$1;; esac; shift; done; [ -z "$o" ] || cp "$i" "$o"\n' > "$d/strip"
  chmod +x "$d"/*; python3 mac/stubs.py "$d/fw"
}
maclibs() { # $1=arm64|amd64
  have mac-$1 && return; src; cd deps/src
  local a=$1 D=$ROOT/deps/mac-$1 Z=$ROOT/deps/mactool P=arm64; [ $a = amd64 ] && P=x86_64
  local C="-DCMAKE_SYSTEM_NAME=Darwin -DCMAKE_SYSTEM_PROCESSOR=$P -DCMAKE_OSX_ARCHITECTURES= -DCMAKE_C_COMPILER=$Z/$a-cc -DCMAKE_CXX_COMPILER=$Z/$a-cxx -DCMAKE_AR=$Z/ar -DCMAKE_RANLIB=$Z/ranlib -DCMAKE_INSTALL_NAME_TOOL=/bin/true -DCMAKE_INSTALL_PREFIX=$D -DCMAKE_POSITION_INDEPENDENT_CODE=ON"
  rm -rf b?-mac-$a; mkdir bv-mac-$a
  cmake -S opus -B bo-mac-$a $OPUSF $C >/dev/null; make -C bo-mac-$a -j"$J" install >/dev/null
  cmake -S libaom-$AOM -B ba-mac-$a $AOMF $C -DCMAKE_INSTALL_LIBDIR=lib -DAOM_TARGET_CPU=$P >/dev/null; make -C ba-mac-$a -j"$J" install >/dev/null
  (cd bv-mac-$a; STRIP=$Z/strip CC=$Z/$a-cc CXX=$Z/$a-cxx LD=$Z/$a-cc AR=$Z/ar ../vpx/configure --target=$P-darwin22-gcc --prefix="$D" $VPXF >/dev/null && make -j"$J" install >/dev/null)
  cd "$ROOT"
}
trap 'rm -f -- ./-.o' EXIT # zig 检查编译器时留下的空文件
mkdir -p dist
case "${1:-linux}" in
  linux) CGO_ENABLED=1 go build -trimpath -ldflags "$(ld hophome-linux-amd64)" -o dist/hophome-linux-amd64 ./cmd/hophome;;
  relay) for a in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH=$a go build -trimpath -ldflags "$(ld hophome-relay-linux-$a)" -o dist/hophome-relay-linux-$a ./cmd/hophome; done;;
  windows) winlibs; D=$ROOT/deps/windows
    CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC=x86_64-w64-mingw32-gcc-posix CXX=x86_64-w64-mingw32-g++-posix CGO_CFLAGS="-O2 -I$D/include" CGO_LDFLAGS="-L$D/lib" go build -trimpath -ldflags "$(ld hophome-windows-amd64.exe)" -o dist/hophome-windows-amd64.exe ./cmd/hophome;;
  mac-arm64|mac-amd64) a=${1#mac-}; mactool $a; maclibs $a; D=$ROOT/deps/mac-$a Z=$ROOT/deps/mactool
    CGO_ENABLED=1 GOOS=darwin GOARCH=$a CC=$Z/$a-cc CXX=$Z/$a-cxx CGO_CFLAGS="-O2 -I$D/include" CGO_LDFLAGS="-L$D/lib -F$Z/fw -L$Z/fw" go build -trimpath -ldflags "$(ld hophome-mac-$a)" -o dist/hophome-mac-$a ./cmd/hophome;;
  libs) case "$2" in windows) winlibs;; mac-*) mactool ${2#mac-}; maclibs ${2#mac-};; esac;;
  *) echo "用法：./build.sh linux | relay | windows | mac-arm64 | mac-amd64"; exit 1;;
esac
ls -l dist 2>/dev/null || true
