// Command mockserver runs the golden-test mock server (see package golden/mock)
// on a fixed port: `go run ./golden/mockserver [-addr :18080]`.
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/restcli/restcli/v3/golden/mock"
)

func main() {
	addr := flag.String("addr", mock.DefaultAddr, "listen address")
	flag.Parse()
	log.Printf("golden mock server listening on %s", *addr)
	srv := &http.Server{Addr: *addr, Handler: mock.Handler(), ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
