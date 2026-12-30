variable "VERSION" {
  default = "dev"
}

group "default" {
  targets = ["lint", "docs-check", "test", "test-tofu", "build"]
}

target "lint" {
  target = "lint"
  output = ["type=cacheonly"]
}

# Regenerates docs/ from the schema and examples/.
target "docs" {
  target = "docs"
  output = ["type=local,dest=docs"]
}

target "docs-check" {
  target = "docs-check"
  output = ["type=cacheonly"]
}

target "test" {
  target = "test"
  output = ["type=cacheonly"]
}

target "test-tofu" {
  target = "test-tofu"
  output = ["type=cacheonly"]
}

# Acceptance tests against the real API, never cached:
#   HROBOT_USERNAME=... HROBOT_PASSWORD=... docker buildx bake smoke
target "smoke" {
  target          = "smoke"
  output          = ["type=cacheonly"]
  no-cache-filter = ["smoke"]
  secret = [
    "id=HROBOT_USERNAME,env=HROBOT_USERNAME",
    "id=HROBOT_PASSWORD,env=HROBOT_PASSWORD",
  ]
}

# The same tests, read-only: safe for a production account.
target "smoke-readonly" {
  inherits = ["smoke"]
  args     = { HROBOT_TEST_READONLY = "1" }
}

# Archives, SHA256SUMS and its signature in ./dist for the tag at HEAD:
#   GPG_PRIVATE_KEY=... GPG_PASSPHRASE=... docker buildx bake release
target "release" {
  target          = "release"
  contexts        = { git = ".git" }
  no-cache-filter = ["dist"]
  secret = [
    "id=GPG_PRIVATE_KEY,env=GPG_PRIVATE_KEY",
    "id=GPG_PASSPHRASE,env=GPG_PASSPHRASE",
  ]
  output = ["type=local,dest=dist"]
}

# The same archives unsigned, for any commit: to check them before tagging.
target "release-snapshot" {
  inherits = ["release"]
  args     = { SNAPSHOT = "1" }
  secret   = []
}

target "build" {
  target = "binary"
  args   = { VERSION = VERSION }
  output = ["type=local,dest=bin"]
}
