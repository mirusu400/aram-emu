package carrier

import "net/http"

func setRouteFetchPolicy(req *http.Request) {
	// Fetch handles redirects below net/http's CheckRedirect hook.
	req.Header.Set("js.fetch:redirect", "error")
	req.Header.Set("js.fetch:credentials", "omit")
}
