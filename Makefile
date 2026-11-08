# build, test, and lint. A language with no sources is skipped.
# ONLY=go or ONLY=odin runs one language. The default is both.

ONLY ?= all

ifneq ($(ONLY),all)
ifneq ($(ONLY),go)
ifneq ($(ONLY),odin)
$(error ONLY must be all, go, or odin)
endif
endif
endif

.PHONY: build test lint

build test lint:
	@ONLY='$(ONLY)' TARGET='$@' bash '$(dir $(lastword $(MAKEFILE_LIST)))scripts/ci.sh'
