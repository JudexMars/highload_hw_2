FROM alpine:3.22 AS build
RUN apk add --no-cache gcc musl-dev luajit-dev luajit make openssl-dev patch linux-headers
WORKDIR /src
ADD --checksum=sha256:6fa1020494de8c337913fd139d7aa1acb9a020de6f7eb9190753aa4b1e74271e \
    https://codeload.github.com/wg/wrk/tar.gz/refs/tags/4.1.0 /tmp/wrk.tar.gz
RUN tar xzf /tmp/wrk.tar.gz --strip-components=1
COPY monotonic.patch .
RUN patch -p1 < monotonic.patch && make -j2 WITH_LUAJIT=/usr WITH_OPENSSL=/usr \
    VER=4.1.0-monotonic CFLAGS="-O2 -D_DEFAULT_SOURCE -I/usr/include/luajit-2.1 -include time.h"

FROM alpine:3.22
RUN apk add --no-cache libssl3 luajit
COPY --from=build /src/wrk /usr/local/bin/wrk
ENTRYPOINT ["wrk"]
