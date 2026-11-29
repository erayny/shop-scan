//go:build !(windows && amd64 && desktop)

package main

import "errors"

const helperAvailable = false

func startHelper32(port int) (func(), error) {
	return nil, errors.New("this build has no 32-bit helper")
}
