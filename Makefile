GREMLINS_VERSION := v0.6.0

# The file holding the quota logic: state derivation and window calculations.
MUTATION_TARGET := reading.go

# gremlins can only exclude files, so exclude subdirectories and every other
# root file.
MUTATION_EXCLUDES := -E / $(patsubst %,-E '^%$$',$(filter-out $(MUTATION_TARGET),$(wildcard *.go)))

# Mutate the quota logic and fail if any mutant survives the root package's
# tests. The target file is a prerequisite because gremlins reports success when
# it finds nothing to mutate. -count=1 keeps a cached test run from shrinking
# the per-mutant timeout, which gremlins derives from the first run.
.PHONY: mutation
mutation: $(MUTATION_TARGET)
	@GOFLAGS="$$GOFLAGS -count=1" go run github.com/go-gremlins/gremlins/cmd/gremlins@$(GREMLINS_VERSION) \
		unleash --config .gremlins.yaml $(MUTATION_EXCLUDES) .
