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

target "build" {
  target = "binary"
  args   = { VERSION = VERSION }
  output = ["type=local,dest=bin"]
}
