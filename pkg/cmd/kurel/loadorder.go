package kurel

import (
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
)

// registerOrder returns the indexes of files in the order to register them
// (go-kure/launcher#1873): each file after every file that provides a name it needs, and files
// with no such link in the order given, so a build does not depend on how its files are named.
// provides[i] and needs[i] are the names of files[i]. A name a file provides itself, or that no
// file provides, adds no link: the registration judges it. Files that need each other in a
// cycle are refused, naming them in the order of the cycle; what names the kind of file.
func registerOrder(what string, files []string, provides, needs [][]string) ([]int, error) {
	providers := map[string][]int{}
	for i, names := range provides {
		for _, name := range names {
			providers[name] = append(providers[name], i)
		}
	}
	// A file not visited yet is in state 0.
	const (
		open = iota + 1
		done
	)
	state := make([]int, len(files))
	order := make([]int, 0, len(files))
	var path []int
	var visit func(i int) error
	visit = func(i int) error {
		switch state[i] {
		case done:
			return nil
		case open:
			cycle := append(slices.Clone(path[slices.Index(path, i):]), i)
			quoted := make([]string, len(cycle))
			for k, j := range cycle {
				quoted[k] = strconv.Quote(files[j])
			}
			return errors.Errorf("%s each need another to register first, in a cycle: %s", what, strings.Join(quoted, " -> "))
		}
		state[i] = open
		path = append(path, i)
		for _, name := range needs[i] {
			for _, j := range providers[name] {
				if j == i {
					continue
				}
				if err := visit(j); err != nil {
					return err
				}
			}
		}
		path = path[:len(path)-1]
		state[i] = done
		order = append(order, i)
		return nil
	}
	for i := range files {
		if err := visit(i); err != nil {
			return nil, err
		}
	}
	return order, nil
}
