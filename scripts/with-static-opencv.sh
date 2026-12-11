#!/usr/bin/env bash
# Runs a cargo command with OpenCV linked in statically, so what it builds needs nothing installed
# next to it. Builds the OpenCV modules the detector uses once (under target/), then runs the
# command with the opencv crate pointed at them. Runs natively on Linux, macOS and Windows (Git
# Bash, MSVC).
#
#   scripts/with-static-opencv.sh cargo build --release
#
# What cargo builds lands in target/release, or with ARCH on a Mac in target/<triple>/release.
#
# Needs cmake, a C++ compiler, cargo and libclang (LIBCLANG_PATH) for the opencv crate's bindings.
set -euo pipefail
cd "$(dirname "$0")/.."

version=${OPENCV_VERSION:-4.13.0}
case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin; export MACOSX_DEPLOYMENT_TARGET=${MACOSX_DEPLOYMENT_TARGET:-11.0} ;;
  MINGW* | MSYS* | CYGWIN*) os=windows ;;
  *) echo "unsupported OS $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "unsupported arch $(uname -m)" >&2; exit 1 ;;
esac
# On a Mac, ARCH=amd64 or arm64 builds for that architecture whatever the machine's (CI builds the
# Intel binary on an Apple Silicon runner, and its tests run under Rosetta).
cmake_arch=()
if [[ $os == darwin && -n ${ARCH:-} && $ARCH != "$arch" ]]; then
  arch=$ARCH
  apple=$([[ $arch == amd64 ]] && echo x86_64 || echo arm64)
  cmake_arch=(-DCMAKE_OSX_ARCHITECTURES="$apple")
  export CARGO_BUILD_TARGET=$([[ $arch == amd64 ]] && echo x86_64 || echo aarch64)-apple-darwin
fi
winpath() { if [[ $os == windows ]]; then cygpath -m "$1"; else echo "$1"; fi; }

src=target/opencv-$version
prefix=$PWD/target/opencv-static-$os-$arch
if [[ ! -d $src ]]; then
  mkdir -p target
  curl -fsSL "https://github.com/opencv/opencv/archive/refs/tags/$version.tar.gz" | tar -xz -C target
fi
if [[ ! -d $prefix ]]; then
  # The three modules the detector uses (calib3d pulls in features2d and flann), static, no
  # OpenMP (one OpenCV thread per camera, see Board::detect) and no optional accelerators that
  # would add libraries of their own.
  cmake -S "$src" -B "target/opencv-build-$os-$arch" -DCMAKE_BUILD_TYPE=Release \
    -DCMAKE_INSTALL_PREFIX="$(winpath "$prefix")" "${cmake_arch[@]}" \
    -DBUILD_LIST=core,imgproc,calib3d -DBUILD_SHARED_LIBS=OFF -DBUILD_WITH_STATIC_CRT=ON -DBUILD_ZLIB=ON \
    -DBUILD_TESTS=OFF -DBUILD_PERF_TESTS=OFF -DBUILD_EXAMPLES=OFF -DBUILD_opencv_apps=OFF \
    -DBUILD_JAVA=OFF -DBUILD_opencv_python3=OFF \
    -DWITH_OPENMP=OFF -DWITH_IPP=OFF -DWITH_ITT=OFF -DWITH_OPENCL=OFF -DWITH_LAPACK=OFF \
    -DWITH_EIGEN=OFF -DWITH_CAROTENE=OFF -DWITH_KLEIDICV=OFF -DWITH_ADE=OFF -DWITH_PROTOBUF=OFF \
    -DWITH_JPEG=OFF -DWITH_PNG=OFF -DWITH_TIFF=OFF -DWITH_WEBP=OFF -DWITH_OPENJPEG=OFF -DWITH_JASPER=OFF \
    -DWITH_OPENEXR=OFF -DWITH_AVIF=OFF -DWITH_SPNG=OFF -DWITH_JPEGXL=OFF -DCV_TRACE=OFF
  # a bare --parallel is an unbounded make -j on Linux: it ran CI runners out of memory
  cmake --build "target/opencv-build-$os-$arch" --config Release --parallel "${NUMBER_OF_PROCESSORS:-$(getconf _NPROCESSORS_ONLN)}"
  cmake --install "target/opencv-build-$os-$arch" --config Release
fi

# The libraries in link order (dependents first), wherever this platform's layout put them.
libs=() paths=()
for m in opencv_calib3d opencv_features2d opencv_flann opencv_imgproc opencv_core zlib; do
  f=$(find "$prefix" -type f \( -name "lib$m.a" -o -name "$m.lib" -o -name "$m[0-9]*.lib" \) | head -1)
  [[ -n $f ]] || { echo "no $m library under $prefix" >&2; exit 1; }
  name=$(basename "$f")
  name=${name%.*}
  libs+=("static=${name#lib}")
  paths+=("$(winpath "$(dirname "$f")")")
done
[[ $os == windows ]] && libs+=("dylib=ole32") # cv::tempfile's CoCreateGuid
export OPENCV_LINK_LIBS=$(IFS=,; echo "${libs[*]}")
export OPENCV_LINK_PATHS=$(printf '%s\n' "${paths[@]}" | sort -u | paste -sd, -)
export OPENCV_INCLUDE_PATHS=$(winpath "$(dirname "$(find "$prefix" -path '*/opencv2/core/version.hpp' | head -1)")/../..")
export OPENCV_DISABLE_PROBES=pkg_config,cmake,vcpkg_cmake,vcpkg

case $os in
  # libstdc++ in too, so only glibc is left to the system (built on an old glibc)
  # (rustc links with -nodefaultlibs, so -static-libstdc++ alone has no effect; libgcc has the
  # outline atomics libstdc++ calls on arm64)
  linux) export CXXSTDLIB="" RUSTFLAGS="${RUSTFLAGS:-} -C link-arg=-Wl,-Bstatic -C link-arg=-lstdc++ -C link-arg=-lgcc -C link-arg=-Wl,-Bdynamic" ;;
  windows) export OPENCV_MSVC_CRT=static RUSTFLAGS="${RUSTFLAGS:-} -C target-feature=+crt-static" ;;
esac
exec "$@"
