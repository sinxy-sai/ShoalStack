package main

import (
	"slices"
	"strings"
)

type imageVersion struct {
	Name      string   `json:"name"`
	Pinned    string   `json:"sha256,omitempty"`
	Hosts     []string `json:"advertisedHosts"`
	Instances []string `json:"instances"`
}

func (s *server) visibleImage(project, image string) bool {
	grants, private := s.placement.Visibility[image]
	return !private || slices.Contains(grants, project)
}
func (s *server) eligibleCatalog(h host) bool {
	return s.placement.Catalog == "" || h.CatalogID == s.placement.Catalog
}
func (s *server) imageList(v inventory, scope string) any {
	list := map[string]*imageVersion{}
	item := func(name string) *imageVersion {
		if list[name] == nil {
			list[name] = &imageVersion{Name: name, Pinned: s.placement.Digests[name], Hosts: []string{}, Instances: []string{}}
		}
		return list[name]
	}
	for name := range s.placement.Digests {
		if scope == "" || s.visibleImage(scope, name) {
			item(name)
		}
	}
	for _, h := range v.Hosts {
		if !h.Online || !s.eligibleCatalog(h) {
			continue
		}
		for _, name := range h.Images {
			if scope != "" && !s.visibleImage(scope, name) {
				continue
			}
			entry := item(name)
			entry.Hosts = append(entry.Hosts, h.Name)
		}
	}
	for _, d := range v.display().Instances {
		if scope != "" && (d.Project != scope || !s.visibleImage(scope, d.Image)) {
			continue
		}
		entry := item(d.Image)
		entry.Instances = append(entry.Instances, d.ID)
	}
	versions := make([]imageVersion, 0, len(list))
	for _, v := range list {
		versions = append(versions, *v)
	}
	slices.SortFunc(versions, func(a, b imageVersion) int { return strings.Compare(a.Name, b.Name) })
	return map[string]any{"complete": v.complete(), "images": versions}
}
