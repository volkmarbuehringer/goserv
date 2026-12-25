package main

import "testing"

func TestServerTimeoutBudget(t *testing.T) {
	combined := readTimeout + bulkRequestTimeout
	if writeTimeout <= combined {
		t.Fatalf("writeTimeout = %s, want greater than readTimeout + bulkRequestTimeout (%s)", writeTimeout, combined)
	}
	if shutdownTimeout <= writeTimeout {
		t.Fatalf("shutdownTimeout = %s, want greater than writeTimeout (%s)", shutdownTimeout, writeTimeout)
	}
}
