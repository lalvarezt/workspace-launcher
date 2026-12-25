set positional-arguments
export PATH := env("PATH") + ":" + env("HOME") + "/.blood/bin"

default: build

build:
    ./build.sh

test:
    blood test

lint:
    blood check
    blood lint src

run *args:
    @blood run -- "$@" || { code=$?; test "$code" = 130 || exit "$code"; }

install bin_dir="":
    ./install.sh {{if bin_dir == "" { "" } else { "--bin-dir " + quote(bin_dir) }}}
