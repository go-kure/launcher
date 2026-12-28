package kurel

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

// printReport writes to w what a person has to know of a build that succeeded.
// The report holds no value of a Secret, but a Secret's description is the
// package author's text: secrets is what the build writes into its Secrets,
// which no line may repeat.
func printReport(w io.Writer, res *libkurel.BuildResult, secrets []string) {
	report := res.Report
	if report.NamespaceDefaulted {
		printf(w, "namespace %q: no -n given\n", report.Namespace)
	}
	printSecrets(w, report.Secrets, secrets, false)
	printUnrestarted(w, report.UnrestartedSecrets)
	printFindings(w, "", report)
	if len(res.Objects) == 0 {
		printf(w, "warning: no resources generated\n")
	}
}

// printFindings writes what the build left out and what it warns about. A
// generated NetworkPolicy that was left out is one of the warnings.
func printFindings(w io.Writer, indent string, report libkurel.BuildReport) {
	for _, line := range report.OmittedPeers {
		printf(w, "%somitted: %s\n", indent, line)
	}
	for _, warning := range report.Warnings {
		if warning.Path != "" {
			printf(w, "%swarning: %s: %s\n", indent, warning.Path, warning.Text)
			continue
		}
		printf(w, "%swarning: %s\n", indent, warning.Text)
	}
}

// printSecrets writes what has to exist before the manifests are applied: the
// keys to put in each secret store, then the Secrets to create where no store
// is used. With readers, each line ends with the components that declare the
// secret.
func printSecrets(w io.Writer, secrets []oam.RequiredSecret, values []string, readers bool) {
	readBy := func(s oam.RequiredSecret) string {
		if !readers || len(s.ReadBy) == 0 {
			return ""
		}
		names := make([]string, len(s.ReadBy))
		for i, name := range s.ReadBy {
			names[i] = shown(name, values)
		}
		// And the list as a whole: names together can spell a value.
		return "   read by " + shown(strings.Join(names, ", "), values)
	}
	var stores, namespaces []string
	for _, s := range secrets {
		switch {
		case s.Store == "" && !slices.Contains(namespaces, s.Namespace):
			namespaces = append(namespaces, s.Namespace)
		case s.Store != "" && !slices.Contains(stores, s.Store):
			stores = append(stores, s.Store)
		}
	}
	for _, store := range stores {
		printf(w, "Put these values in store %q before you apply:\n", store)
		for _, s := range secrets {
			if s.Store != store {
				continue
			}
			// With a store every key needs its property there, so one the
			// application does not require may be empty, not absent.
			keys := keyList(s.Keys, func(k oam.RequiredSecretKey) string { return k.Property }, "may be empty")
			printf(w, "  put %s at %s in store %s%s%s\n", keys, s.RemoteKey, s.Store, description(s, values), readBy(s))
		}
	}
	for _, namespace := range namespaces {
		printf(w, "Create these Secrets in namespace %s before you apply (no secret store in the platform file):\n", namespace)
		for _, s := range secrets {
			if s.Store != "" || s.Namespace != namespace {
				continue
			}
			keys := keyList(s.Keys, func(k oam.RequiredSecretKey) string { return k.Key }, "optional")
			printf(w, "  %s with %s%s%s\n", s.SecretName, keys, description(s, values), readBy(s))
		}
	}
}

// printUnrestarted writes the Secrets whose change the person has to follow up
// with a restart, and what reads each.
func printUnrestarted(w io.Writer, secrets []oam.UnrestartedSecret) {
	if len(secrets) == 0 {
		return
	}
	width := 0
	for _, s := range secrets {
		width = max(width, len(s.SecretName))
	}
	printf(w, "A change to these Secrets does not restart the workload named; restart it yourself\n")
	for _, s := range secrets {
		var readers []string
		for _, workload := range s.Workloads {
			readers = append(readers, workload.Kind+" "+workload.Name)
		}
		read := "read by " + strings.Join(readers, ", ")
		// No reader to restart: a Job or a CronJob reads the content at each run,
		// and launcher does not see every reader.
		if len(readers) == 0 {
			read = "launcher sees no workload to restart"
		}
		printf(w, "  %-*s  %s\n", width, s.SecretName, read)
	}
}

// secretValues is every value that the manifests write into a Secret, also of a
// Secret inside a list: stringData as it stands, data both as written and
// decoded. An empty one is no value.
func secretValues(manifests []byte) ([]string, error) {
	var values []string
	var walk func(object map[string]any) error
	walk = func(object map[string]any) error {
		items, _ := object["items"].([]any)
		for _, item := range items {
			if inner, ok := item.(map[string]any); ok {
				if err := walk(inner); err != nil {
					return err
				}
			}
		}
		if object["apiVersion"] != "v1" || object["kind"] != "Secret" {
			return nil
		}
		plain, _ := object["stringData"].(map[string]any)
		for _, v := range plain {
			if text, ok := v.(string); ok && text != "" {
				values = append(values, text)
			}
		}
		encoded, _ := object["data"].(map[string]any)
		for _, v := range encoded {
			if text, ok := v.(string); ok && text != "" {
				decoded, err := base64.StdEncoding.DecodeString(text)
				if err != nil {
					return errors.Wrap(err, "decoding the data of a Secret")
				}
				values = append(values, text, string(decoded))
			}
		}
		return nil
	}

	decoder := yaml.NewDecoder(bytes.NewReader(manifests))
	for {
		var object map[string]any
		err := decoder.Decode(&object)
		if errors.Is(err, io.EOF) {
			return values, nil
		}
		if err != nil {
			return nil, errors.Wrap(err, "reading the built manifests")
		}
		if err := walk(object); err != nil {
			return nil, err
		}
	}
}

// keyList joins the names of keys as "a, b and c", each one that is not
// required with note behind it.
func keyList(keys []oam.RequiredSecretKey, name func(oam.RequiredSecretKey) string, note string) string {
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = name(k)
		if !k.Required {
			names[i] += " (" + note + ")"
		}
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

// description is the secret's description on one line, or "". One that holds a
// value of a Secret is left out: the messages of a build land in logs.
func description(s oam.RequiredSecret, values []string) string {
	text := oneLine(s.Description)
	if text == "" {
		return ""
	}
	if holdsSecret(text, values) {
		return "   (description left out: it holds a value of a Secret)"
	}
	return "   (" + text + ")"
}

// holdsSecret reports whether text holds one of values, whatever the white space
// between their words.
func holdsSecret(text string, values []string) bool {
	text = oneLine(text)
	return slices.ContainsFunc(values, func(value string) bool {
		v := oneLine(value)
		return v != "" && strings.Contains(text, v)
	})
}

// oneLine is s with each run of white space as one space, and none around it.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }

// printf writes a line for a person. A stderr that cannot be written leaves no
// place to say so.
func printf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
