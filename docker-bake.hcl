variable "VERSION" {
  default = "dev"
}

group "default" {
  targets = ["lint", "test", "build"]
}

target "lint" {
  target = "lint"
  output = ["type=cacheonly"]
}

target "test" {
  target = "test"
  output = ["type=cacheonly"]
}

# Binary for the local platform in ./bin.
target "build" {
  target = "binary"
  args   = { VERSION = VERSION }
  output = ["type=local,dest=bin"]
}

# Binaries for all supported platforms in ./dist/<os>_<arch>.
target "build-all" {
  inherits = ["build"]
  platforms = [
    "linux/amd64",
    "linux/arm64",
    "darwin/amd64",
    "darwin/arm64",
    "windows/amd64",
    "windows/arm64",
    "freebsd/amd64",
  ]
  output = ["type=local,dest=dist"]
}
