package validate

import (
	"sort"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
)

// index is a lookup over the rendered resources.
type index struct {
	all             []*manifests.Resource
	byID            map[string]*manifests.Resource
	byKindName      map[string][]*manifests.Resource // kind|namespace|name
	byGroupKindName map[string][]*manifests.Resource // group|kind|namespace|name
}

func newIndex(resources []*manifests.Resource, rep *Report) *index {
	idx := &index{
		all:             resources,
		byID:            make(map[string]*manifests.Resource, len(resources)),
		byKindName:      make(map[string][]*manifests.Resource, len(resources)),
		byGroupKindName: make(map[string][]*manifests.Resource, len(resources)),
	}
	for _, r := range resources {
		idx.byID[r.ID()] = r
		idx.byKindName[kindNSName(r.Kind(), r.Namespace(), r.Name())] = append(
			idx.byKindName[kindNSName(r.Kind(), r.Namespace(), r.Name())], r)
		key := groupKindNSName(r.Group(), r.Kind(), r.Namespace(), r.Name())
		idx.byGroupKindName[key] = append(idx.byGroupKindName[key], r)
	}

	// The same group/kind/namespace/name in two API versions is one resource.
	keys := make([]string, 0, len(idx.byGroupKindName))
	for key := range idx.byGroupKindName {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		list := idx.byGroupKindName[key]
		if len(list) > 1 {
			rep.Errorf(list[0].String(), "duplicate resource identity %s declared %d times", key, len(list))
		}
	}
	return idx
}

func (idx *index) find(kind, namespace, name string) []*manifests.Resource {
	return idx.byKindName[kindNSName(kind, namespace, name)]
}

func (idx *index) ofKind(kind string) []*manifests.Resource {
	var out []*manifests.Resource
	for _, r := range idx.all {
		if r.Kind() == kind {
			out = append(out, r)
		}
	}
	return out
}

func kindNSName(kind, namespace, name string) string {
	return kind + "|" + namespace + "|" + name
}

func groupKindNSName(group, kind, namespace, name string) string {
	return group + "|" + kind + "|" + namespace + "|" + name
}
