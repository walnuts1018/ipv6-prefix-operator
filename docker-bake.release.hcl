variable "REGISTRY" {
  default = "ghcr.io"
}

variable "REPO" {
  default = "walnuts1018/ipv6-prefix-operator"
}

variable "RELEASE_TAG" {
  default = "dev"
}

variable "ARCH_KEY" {
  default = "linux-amd64"
}

variable "PLATFORM" {
  default = "linux/amd64"
}

group "default" {
  targets = ["manager"]
}

target "_common" {
  context    = "."
  dockerfile = "Dockerfile"
  platforms  = [PLATFORM]
  cache-from = [
    "type=gha,scope=build-${ARCH_KEY}"
  ]
}

target "manager" {
  inherits = ["_common"]
  target   = "manager"
  cache-to = [
    "type=gha,mode=max,scope=build-${ARCH_KEY},ignore-error=true"
  ]
  output = [
    "type=image,name=${REGISTRY}/${REPO}/manager,push-by-digest=true,name-canonical=true,push=true,compression=zstd"
  ]
}
