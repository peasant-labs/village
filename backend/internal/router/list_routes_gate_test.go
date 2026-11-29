package router

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	schemaRoute "github.com/peasant-labs/schema/route"
)

//go:embed testdata/list_route_exceptions.yaml
var listRouteExceptionsYAML []byte

// requiredListRouteExceptions names the array-response operations intentionally
// lacking an empty-list golden in route_bytes.yaml. Living here prevents
// silent removal of a fixture row.
var requiredListRouteExceptions = []string{
	routeSpec(schemaRoute.VillageShareTranscriptWithGroups),
	routeSpec(schemaRoute.VillageListMyCollectiveSubmissions),
	routeSpec(schemaRoute.VillageListPublicGroups),
	routeSpec(schemaRoute.VillageListPublicGroupsDeprecated),
	routeSpec(schemaRoute.VillageListVisibleGroups),
	routeSpec(schemaRoute.VillageListVisibleGroupsDeprecated),
	routeSpec(schemaRoute.VillageListTags),
	routeSpec(schemaRoute.VillageListPopularTags),
}

func derivedArrayResponseRoutesFrom(doc openAPIDocument) ([]route, error) {
	isArray := func(sch openAPISchema) bool {
		return sch.hasType("array")
	}
	var out []route
	for path, ops := range doc.Paths {
		for method, rawOp := range ops {
			if !isHTTPMethod(method) {
				continue
			}
			var op openAPIOperation
			if err := json.Unmarshal(rawOp, &op); err != nil {
				return nil, fmt.Errorf("%s %s: decode operation: %w", strings.ToUpper(method), path, err)
			}
			arrayResp := false
			for status, rawResp := range op.Responses {
				if !strings.HasPrefix(status, "2") {
					continue
				}
				resolvedResp, err := resolveOpenAPIComponentRefChain(doc, rawResp)
				if err != nil {
					return nil, fmt.Errorf("%s %s status %s: resolve response: %w", strings.ToUpper(method), path, status, err)
				}
				var resp openAPIResponse
				if err := json.Unmarshal(resolvedResp, &resp); err != nil {
					return nil, fmt.Errorf("%s %s status %s: decode response: %w", strings.ToUpper(method), path, status, err)
				}
				for mediaType, media := range resp.Content {
					matched, err := schemaMatchesAnyBranch(doc, media.Schema, isArray, map[string]bool{})
					if err != nil {
						return nil, fmt.Errorf("%s %s status %s [%s]: %w", strings.ToUpper(method), path, status, mediaType, err)
					}
					if matched {
						arrayResp = true
						break
					}
				}
				if arrayResp {
					break
				}
			}
			if arrayResp {
				out = append(out, route{Method: strings.ToUpper(method), Path: path})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return routeKey(out[i].Method, out[i].Path) < routeKey(out[j].Method, out[j].Path)
	})
	return out, nil
}

func derivedArrayResponseRoutes(t *testing.T) []route {
	t.Helper()
	out, err := derivedArrayResponseRoutesFrom(parseServedOpenAPIDocument(t))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestListRoutes_MatchServedDocument derives every 2xx success response whose
// resolved schema (or any allOf/anyOf/oneOf branch) is an array from the served
// contract and asserts each has an empty-list golden in route_bytes.yaml or a
// recorded exception.
func TestListRoutes_MatchServedDocument(t *testing.T) {
	derived := map[string]string{}
	contractPaths := map[string]map[string]json.RawMessage{}
	for _, r := range derivedArrayResponseRoutes(t) {
		key := routeKey(r.Method, r.Path)
		derived[key] = r.Method + " " + r.Path
		if contractPaths[r.Path] == nil {
			contractPaths[r.Path] = map[string]json.RawMessage{}
		}
		contractPaths[r.Path][strings.ToLower(r.Method)] = nil
	}

	goldens := map[string]string{}
	for _, c := range routeByteCases(t) {
		if c.Status < 200 || c.Status >= 300 || c.SharedRows || strings.TrimSpace(c.Body) != "[]" {
			continue
		}
		if matched, err := matchContractOperationPath(contractPaths, c.Method, c.Path); err == nil {
			goldens[routeKey(c.Method, matched)] = c.Name
		}
	}

	exceptions := map[string]string{}
	for _, ex := range loadContractGateExceptions(t, "list route exceptions", listRouteExceptionsYAML, requiredListRouteExceptions) {
		key := routeKey(ex.Method, ex.Path)
		exceptions[key] = ex.Method + " " + ex.Path
	}

	for key, name := range exceptions {
		if _, ok := derived[key]; !ok {
			t.Errorf("list route exception %s does not have a 2xx array response in the served contract", name)
		}
		if golden, dup := goldens[key]; dup {
			t.Errorf("list route %s has both empty-list golden %q and a recorded exception", name, golden)
		}
	}
	for key, name := range derived {
		_, hasGolden := goldens[key]
		_, hasException := exceptions[key]
		if !hasGolden && !hasException {
			t.Errorf("served array-response operation %s has no empty-list golden in route_bytes.yaml and no row in list_route_exceptions.yaml", name)
		}
	}
}
