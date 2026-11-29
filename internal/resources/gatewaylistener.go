package resources

import (
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// GatewayListener names one Gateway API listener — 23b's "↵ on a listener
// filters to attached routes" destination scope. Attachment is a relation
// the route's own status records, not something its name says, so the
// HTTPRoute list narrows by RouteAttachedToListener rather than by the
// fuzzy name filter.
type GatewayListener struct {
	Namespace string // the Gateway's namespace
	Gateway   string
	Name      string // spec.listeners[].name
	Protocol  string // spec.listeners[].protocol, e.g. "HTTPS"
	Hostname  string // spec.listeners[].hostname; "" accepts any hostname
}

// Label renders the scope the way the route list's breadcrumb names it:
// "gw/public › https".
func (l GatewayListener) Label() string {
	return "gw/" + l.Gateway + " › " + l.Name
}

// RouteAttachedToListener reports whether route is attached to listener —
// the Gateway API rule the controller applies when it counts a listener's
// status.listeners[].attachedRoutes, read back from the route's own status:
// a status.parents entry for this Gateway must be Accepted, and either name
// the listener as its sectionName or, with no sectionName, be one the
// listener admits — an HTTP-family listener whose hostname intersects the
// route's.
func RouteAttachedToListener(route *unstructured.Unstructured, listener GatewayListener) bool {
	for _, parent := range RouteParents(route) {
		if parent.Kind != "Gateway" || parent.Namespace != listener.Namespace || parent.Name != listener.Gateway || !parent.Accepted {
			continue
		}
		if parent.Section != "" {
			if parent.Section == listener.Name {
				return true
			}
			continue
		}
		if !strings.EqualFold(listener.Protocol, "HTTP") && !strings.EqualFold(listener.Protocol, "HTTPS") {
			continue
		}
		if routeHostnamesIntersect(route, listener.Hostname) {
			return true
		}
	}
	return false
}

// routeHostnamesIntersect applies the Gateway API hostname-intersection
// rule: a listener without a hostname, or a route without hostnames, admits
// any; otherwise one route hostname must equal the listener's or be covered
// by a wildcard on either side.
func routeHostnamesIntersect(route *unstructured.Unstructured, listenerHost string) bool {
	if listenerHost == "" {
		return true
	}
	hosts, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
	if len(hosts) == 0 {
		return true
	}
	for _, h := range hosts {
		if h == listenerHost || wildcardCovers(listenerHost, h) || wildcardCovers(h, listenerHost) {
			return true
		}
	}
	return false
}

// wildcardCovers reports whether wildcard ("*.example.com") matches host:
// host must end in the wildcard's suffix and add at least one label of its
// own, so "*.example.com" covers "a.example.com" and "*.a.example.com" but
// not "example.com".
func wildcardCovers(wildcard, host string) bool {
	suffix, ok := strings.CutPrefix(wildcard, "*")
	if !ok || !strings.HasPrefix(suffix, ".") {
		return false
	}
	return len(host) > len(suffix) && strings.HasSuffix(host, suffix)
}
