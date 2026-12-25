#!/bin/sh
# Build wrk2 at a fixed commit. Its bundled LuaJIT 2.0 has no arm64 port, so
# on arm64 the build links Debian's LuaJIT 2.1 instead (with the Lua 5.1
# luaL_reg name mapped to luaL_Reg), drops an unused x86 header and fixes
# getopt's char result (see below). Never fails the image:
# if the build breaks, /tools/wrk2 is a stub that says so.
set -u
rev=$1
cd /tmp && git clone -q https://github.com/giltene/wrk2 && cd wrk2 && git checkout -q "$rev" || exit 0
if [ "$(dpkg --print-architecture)" != amd64 ]; then
  lib=$(find /usr/lib -name libluajit-5.1.a | head -1)
  mkdir -p deps/luajit/src
  cp /usr/include/luajit-2.1/*.h deps/luajit/src/
  cp "$lib" deps/luajit/src/libluajit.a
  ln -sf "$(command -v luajit)" deps/luajit/src/luajit
  cp -r /usr/share/luajit-2.1*/jit deps/luajit/src/ 2>/dev/null || true
  touch deps/luajit/src/libluajit.a
  # x86intrin.h is included but unused: the code calls the portable __builtin_clzll.
  sed -i '/x86intrin.h/d' src/hdr_histogram.c
  # getopt's result is stored in a char, which is unsigned on arm64, so the
  # -1 end marker never matches and every command line prints the usage.
  sed -i 's/char c, \*\*header = headers;/int c; char **header = headers;/' src/wrk.c
fi
if make -j4 CFLAGS="-std=gnu99 -O2 -D_REENTRANT -DluaL_reg=luaL_Reg -Wno-error=implicit-function-declaration -Wno-error=incompatible-pointer-types -Wno-error=int-conversion -I deps/luajit/src" > /tmp/wrk2-build.log 2>&1 && ./wrk -v >/dev/null 2>&1; [ -x ./wrk ]; then
  cp wrk /tools/wrk2
else
  tail -30 /tmp/wrk2-build.log
  printf '#!/bin/sh\necho "wrk2 did not build on this architecture; see build-wrk2.sh" >&2; exit 1\n' > /tools/wrk2
  chmod +x /tools/wrk2
fi
