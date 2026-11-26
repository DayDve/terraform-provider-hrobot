variable "VERSION" {
  default = "dev"
}

group "default" {
  targets = ["lint", "docs-check", "test", "build"]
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

target "build" {
  target = "binary"
  args   = { VERSION = VERSION }
  output = ["type=local,dest=bin"]
}
