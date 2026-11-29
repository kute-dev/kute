package resources

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func routeWithParent(ns string, parentRef map[string]any, accepted string, hostnames ...string) *unstructured.Unstructured {
	hosts := make([]any, len(hostnames))
	for i, h := range hostnames {
		hosts[i] = h
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "r", "namespace": ns},
		"spec":     map[string]any{"hostnames": hosts},
		"status": map[string]any{"parents": []any{map[string]any{
			"parentRef":  parentRef,
			"conditions": []any{map[string]any{"type": "Accepted", "status": accepted}},
		}}},
	}}
}

func TestRouteAttachedToListener(t *testing.T) {
	https := GatewayListener{Namespace: "edge", Gateway: "public", Name: "https", Protocol: "HTTPS", Hostname: "*.example.com"}
	anyHost := GatewayListener{Namespace: "edge", Gateway: "public", Name: "http", Protocol: "HTTP"}
	tcp := GatewayListener{Namespace: "edge", Gateway: "public", Name: "db", Protocol: "TCP"}
	gw := func(extra map[string]any) map[string]any {
		ref := map[string]any{"name": "public"}
		for k, v := range extra {
			ref[k] = v
		}
		return ref
	}
	for _, tc := range []struct {
		name     string
		route    *unstructured.Unstructured
		listener GatewayListener
		want     bool
	}{
		{"section names the listener", routeWithParent("edge", gw(map[string]any{"sectionName": "https"}), "True"), https, true},
		{"section names another listener", routeWithParent("edge", gw(map[string]any{"sectionName": "http"}), "True"), https, false},
		{"not accepted", routeWithParent("edge", gw(map[string]any{"sectionName": "https"}), "False"), https, false},
		{"another gateway", routeWithParent("edge", map[string]any{"name": "private", "sectionName": "https"}, "True"), https, false},
		{"same gateway name in another namespace", routeWithParent("apps", gw(map[string]any{"sectionName": "https"}), "True"), https, false},
		{"cross-namespace parentRef", routeWithParent("apps", gw(map[string]any{"namespace": "edge", "sectionName": "https"}), "True"), https, true},
		{"no section, hostname under listener wildcard", routeWithParent("edge", gw(nil), "True", "shop.example.com"), https, true},
		{"no section, hostname outside listener wildcard", routeWithParent("edge", gw(nil), "True", "shop.other.com"), https, false},
		{"no section, wildcard does not cover its apex", routeWithParent("edge", gw(nil), "True", "example.com"), https, false},
		{"no section, route wildcard narrower than listener's", routeWithParent("edge", gw(nil), "True", "*.shop.example.com"), https, true},
		{"no section, no route hostnames", routeWithParent("edge", gw(nil), "True"), https, true},
		{"no section, listener accepts any hostname", routeWithParent("edge", gw(nil), "True", "anything.io"), anyHost, true},
		{"no section, non-HTTP listener", routeWithParent("edge", gw(nil), "True"), tcp, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RouteAttachedToListener(tc.route, tc.listener); got != tc.want {
				t.Fatalf("RouteAttachedToListener = %v, want %v", got, tc.want)
			}
		})
	}
}
