package http_test

import (
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
)

func TestOpenAPIContract_RoutesMatchSpec(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to locate test file")
	}
	specPath := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "api", "openapi.yaml"))

	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile(specPath)
	if err != nil {
		t.Fatalf("load openapi spec %s: %v", specPath, err)
	}

	specRoutes := make(map[string]struct{})
	for path, pathItem := range doc.Paths.Map() {
		for method := range pathItem.Operations() {
			key := fmt.Sprintf("%s %s", strings.ToUpper(method), path)
			specRoutes[key] = struct{}{}
		}
	}

	router := deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{}), deliveryhttp.RouterOptions{})
	routerRoutes := make(map[string]struct{})
	err = chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		key := fmt.Sprintf("%s %s", strings.ToUpper(method), route)
		routerRoutes[key] = struct{}{}
		return nil
	})
	if err != nil {
		t.Fatalf("walk router: %v", err)
	}

	var missingFromSpec []string
	for key := range routerRoutes {
		if _, exists := specRoutes[key]; !exists {
			missingFromSpec = append(missingFromSpec, key)
		}
	}
	sort.Strings(missingFromSpec)
	if len(missingFromSpec) > 0 {
		t.Errorf("routes registered in router but missing from api/openapi.yaml: %v", missingFromSpec)
	}

	var missingFromRouter []string
	for key := range specRoutes {
		if _, exists := routerRoutes[key]; !exists {
			missingFromRouter = append(missingFromRouter, key)
		}
	}
	sort.Strings(missingFromRouter)
	if len(missingFromRouter) > 0 {
		t.Errorf("routes defined in api/openapi.yaml but missing from router: %v", missingFromRouter)
	}
}
