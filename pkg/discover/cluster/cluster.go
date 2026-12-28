// Package cluster reads from a running cluster what package discover writes a
// draft platform file from. It reads only: every request it sends is a GET, and
// no Secret is asked for.
package cluster

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/go-kure/launcher/pkg/discover"
	"github.com/go-kure/launcher/pkg/errors"
)

const (
	// pageSize is the most objects one list request asks for.
	pageSize = 500
	// requestTimeout bounds each request where the config states no bound.
	requestTimeout = 30 * time.Second
	// reasonLength bounds the client's own text in the reason of an entry of
	// Unread: the reason is written into a file people commit.
	reasonLength = 200
)

// Read reads the server's version, the APIs it serves and the objects of
// [discover.Resources]. The result has no Name.
//
// A server that does not tell its version, or refuses the login, is an error.
// What else cannot be read is named in the result's Unread, and a kind the
// server does not serve is nothing at all.
func Read(ctx context.Context, config *rest.Config) (discover.Cluster, error) {
	var out discover.Cluster

	config = rest.CopyConfig(config)
	if config.Timeout == 0 {
		config.Timeout = requestTimeout
	}
	// A warning of the server is not about the draft.
	config.WarningHandler = rest.NoWarnings{}
	config.WarningHandlerWithContext = rest.NoWarnings{}

	// Before a client is made: the library quotes an address it cannot use.
	at, err := address(config)
	if err != nil {
		return out, err
	}
	server, err := discovery.NewDiscoveryClientForConfig(config)
	if err != nil {
		return out, errors.Wrap(err, "making a client")
	}
	objects, err := dynamic.NewForConfig(config)
	if err != nil {
		return out, errors.Wrap(err, "making a client")
	}

	version, err := server.ServerVersionWithContext(ctx)
	if err != nil {
		return out, errors.Wrapf(cause(err), "asking %s for its version", at)
	}
	out.ServerVersion = version.GitVersion

	// unread adds an entry for what failed, or ends the read.
	unread := func(group, resource string, err error) error {
		if apierrors.IsUnauthorized(err) {
			return errors.Wrap(cause(err), "the server refused the login")
		}
		if ctx.Err() != nil {
			return errors.Wrap(ctx.Err(), "reading the cluster")
		}
		out.Unread = append(out.Unread, discover.Unread{Group: group, Resource: resource, Reason: reason(err, config.Timeout)})
		return nil
	}

	_, lists, err := server.ServerGroupsAndResourcesWithContext(ctx)
	failed, partial := discovery.GroupDiscoveryFailedErrorGroups(err)
	switch {
	case apierrors.IsUnauthorized(err):
		return out, errors.Wrap(cause(err), "the server refused the login")
	case err != nil && !partial:
		return out, errors.Wrapf(cause(err), "reading which APIs the server at %s serves", at)
	}
	versions := make([]schema.GroupVersion, 0, len(failed))
	for gv := range failed {
		versions = append(versions, gv)
	}
	slices.SortFunc(versions, func(a, b schema.GroupVersion) int { return strings.Compare(a.String(), b.String()) })
	for _, gv := range versions {
		if err := unread(gv.Group, gv.Version, failed[gv]); err != nil {
			return out, err
		}
	}
	listed := map[schema.GroupVersionResource]bool{}
	for _, list := range lists {
		if list == nil {
			continue
		}
		out.APIs = append(out.APIs, *list)
		gv, err := schema.ParseGroupVersion(list.GroupVersion)
		if err != nil {
			return out, errors.Wrapf(err, "reading which APIs the server at %s serves", at)
		}
		for _, r := range list.APIResources {
			listed[gv.WithResource(r.Name)] = true
		}
	}

	for _, r := range discover.Resources() {
		// A kind discovery does not serve is not asked for: a server judges the
		// rights first, and would refuse a login a kind that is not there. Of a
		// version discovery could not read, nothing is known.
		resource := schema.GroupVersionResource{Group: r.Group, Version: r.Version, Resource: r.Resource}
		if !listed[resource] && !slices.Contains(versions, resource.GroupVersion()) {
			continue
		}
		items, err := list(ctx, objects.Resource(resource))
		switch {
		case apierrors.IsNotFound(err):
		case err != nil:
			if err := unread(r.Group, r.Resource, err); err != nil {
				return out, err
			}
		default:
			out.Objects = append(out.Objects, items...)
		}
	}
	return out, nil
}

// list reads every page of one kind, or nothing: a part of a list would read
// as all of it.
func list(ctx context.Context, client dynamic.ResourceInterface) ([]unstructured.Unstructured, error) {
	var out []unstructured.Unstructured
	options := metav1.ListOptions{Limit: pageSize}
	for {
		page, err := client.List(ctx, options)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		options.Continue = page.GetContinue()
		if options.Continue == "" {
			return out, nil
		}
	}
}

// address is the server's URL as the client asks it, without the login, the
// query and the fragment it may carry. The client's own function picks the
// scheme of an address that has none.
func address(config *rest.Config) (string, error) {
	server, _, err := rest.DefaultServerUrlFor(config)
	if err != nil {
		return "", errors.New("the server address is not a URL or a host:port pair")
	}
	server.User = nil
	server.RawQuery, server.ForceQuery = "", false
	server.Fragment, server.RawFragment = "", ""
	// client-go reads a kubeconfig's server as a request URI, so a fragment after a path
	// arrives as part of the path.
	if path, _, found := strings.Cut(server.Path, "#"); found {
		server.Path, server.RawPath = path, ""
	}
	return server.String(), nil
}

// cause is the error without the request it came from, whose URL may carry the
// user's login.
func cause(err error) error {
	var request *url.Error
	if errors.As(err, &request) {
		return request.Err
	}
	return err
}

// reason says why something could not be read. The text of a refusal names the
// user's login, so a refusal and a request without an answer have words of
// their own.
func reason(err error, timeout time.Duration) string {
	var network net.Error
	switch {
	case apierrors.IsForbidden(err):
		return "you may not list it"
	case errors.As(err, &network) && network.Timeout():
		return fmt.Sprintf("no answer within %g s", timeout.Seconds())
	}
	err = cause(err)
	// Kubernetes writes the user as `User "name"`.
	if strings.Contains(strings.ToLower(err.Error()), `user "`) {
		return "the server's text names a user and is left out"
	}
	text := []rune(err.Error())
	if len(text) > reasonLength {
		return string(text[:reasonLength]) + "..."
	}
	return string(text)
}
