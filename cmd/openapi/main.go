// Command openapi writes the service's OpenAPI 3.1 document to stdout.
//
// CI generates the client SDKs from this output. Building the spec from the
// checkout keeps the generated SDKs in step with the revision under test, which
// fetching the document from a deployed instance cannot do.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/tetedu/tuitio-backend/internal/api"
)

func main() {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(api.OpenAPIDocument()); err != nil {
		fmt.Fprintf(os.Stderr, "write openapi document: %v\n", err)
		os.Exit(1)
	}
}
