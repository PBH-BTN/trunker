#!/bin/sh

if [ -z "$RUN_ENV" ]; then
    export RUN_ENV="prod"
fi

CURDIR=$(cd $(dirname $0); pwd)

if [ "X$1" != "X" ]; then
    RUNTIME_ROOT=$1
else
    RUNTIME_ROOT=${CURDIR}
fi

export KITEX_RUNTIME_ROOT=$RUNTIME_ROOT
export KITEX_LOG_DIR="$RUNTIME_ROOT/log"

if [ ! -d "$KITEX_LOG_DIR/app" ]; then
    mkdir -p "$KITEX_LOG_DIR/app"
fi

if [ ! -d "$KITEX_LOG_DIR/rpc" ]; then
    mkdir -p "$KITEX_LOG_DIR/rpc"
fi

RUN_NAME="pbh.btn.trunker"

#inject some environment variables
if [ -z "$GOGC" ]; then
    export GOGC=300
fi
# Set GOMEMLIMIT (e.g. GOMEMLIMIT=4GiB) to cap memory usage instead of manual runtime.GC().

exec bin/${RUN_NAME}