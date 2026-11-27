package main

import "errors"

var errSSHAskpassUnsupported = errors.New("saved SSH password delivery requires Linux or macOS")
