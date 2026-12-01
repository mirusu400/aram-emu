//go:build !js || !wasm

package carrier

import "net/http"

func setRouteFetchPolicy(*http.Request) {}
