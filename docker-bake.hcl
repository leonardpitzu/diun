variable "GO_VERSION" {
  default = null
}

variable "DESTDIR" {
  default = "./bin"
}

# GITHUB_REF is the ref that triggers the workflow, used as the version when a
# tag is pushed.
variable "GITHUB_REF" {
  default = ""
}

target "_common" {
  args = {
    GO_VERSION = GO_VERSION
    GIT_REF    = GITHUB_REF
  }
}

# Special target: https://github.com/docker/metadata-action#bake-definition
target "docker-metadata-action" {
  tags = ["diun:local"]
}

group "default" {
  targets = ["image-local"]
}

# Single-platform image (native runner arch = linux/amd64) pushed to GHCR.
target "image" {
  inherits = ["_common", "docker-metadata-action"]
}

target "image-local" {
  inherits = ["image"]
  output   = ["type=docker"]
}

# Maintenance: refresh the vendored Go modules after editing personal patches.
target "vendor" {
  inherits   = ["_common"]
  dockerfile = "./hack/vendor.Dockerfile"
  target     = "update"
  output     = ["."]
}

target "vendor-validate" {
  inherits   = ["_common"]
  dockerfile = "./hack/vendor.Dockerfile"
  target     = "validate"
  output     = ["type=cacheonly"]
}
