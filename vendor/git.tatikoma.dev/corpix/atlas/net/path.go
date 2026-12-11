package net

import "git.tatikoma.dev/corpix/atlas/errors"

const (
	pathWalkHopLimit = 16

	pathKindVeth   = "veth"
	pathKindBridge = "bridge"
)

type pathHop struct {
	namespace string
	entry     int
}

type pathWalk struct {
	namespaces  map[string]NsHandle
	visitedHops map[pathHop]void
	visitedNs   map[string]void
	ip          IP
	egresses    []RouteEgress
	queue       []pathHop
	hops        int
}

func (w *pathWalk) run(start string) error {
	w.queue = append(w.queue, pathHop{namespace: start})
	w.visitedHops[pathHop{namespace: start}] = void{}
	for len(w.queue) > 0 && w.hops < pathWalkHopLimit {
		hop := w.queue[0]
		w.queue = w.queue[1:]
		w.hops++

		next, err := w.hop(hop)
		if err != nil {
			return err
		}
		for _, candidate := range next {
			if _, ok := w.visitedHops[candidate]; ok {
				continue
			}
			w.visitedHops[candidate] = void{}
			w.queue = append(w.queue, candidate)
		}
	}
	return nil
}

// hop records every device the path touches in one namespace and reports the
// namespaces it continues into. A device it cannot follow ends that branch with
// what has already been recorded rather than failing the whole walk.
func (w *pathWalk) hop(hop pathHop) ([]pathHop, error) {
	var next []pathHop
	err := WithNamedNs(hop.namespace, func() error {
		if hop.entry > 0 {
			link, err := GetLinkByIndex(hop.entry)
			if err != nil {
				return err
			}
			w.record(hop.namespace, link, 0)
		}

		if _, ok := w.visitedNs[hop.namespace]; ok {
			return nil
		}
		w.visitedNs[hop.namespace] = void{}

		egresses, err := GetRouteEgressTo(w.ip)
		if err != nil {
			return err
		}
		for _, egress := range egresses {
			egress.Namespace = hop.namespace
			w.egresses = append(w.egresses, egress)

			link, err := GetLinkByIndex(egress.LinkIndex)
			if err != nil {
				return err
			}
			next = append(next, w.crossings(hop.namespace, link)...)
		}
		return nil
	})
	return next, err
}

// crossings reports where the path leaves namespace through link. A bridge is
// resolved to its ports, whose MTUs constrain the path the same way and which
// are the devices that actually cross.
func (w *pathWalk) crossings(namespace string, link Link) []pathHop {
	devices := []Link{link}
	if link.Type() == pathKindBridge {
		ports, err := GetLinkList()
		if err != nil {
			return nil
		}
		for _, port := range ports {
			if port.Attrs().MasterIndex != link.Attrs().Index {
				continue
			}
			w.record(namespace, port, 0)
			devices = append(devices, port)
		}
	}

	var out []pathHop
	for _, device := range devices {
		if device.Type() != pathKindVeth {
			continue
		}
		peer, ok := w.peerNamespace(device)
		if !ok {
			continue
		}
		out = append(out, pathHop{namespace: peer, entry: device.Attrs().ParentIndex})
	}
	return out
}

// peerNamespace resolves the namespace on the other side of link, which is only
// knowable for namespaces this agent holds a handle for.
func (w *pathWalk) peerNamespace(link Link) (string, bool) {
	if link.Attrs().NetNsID < 0 || link.Attrs().ParentIndex <= 0 {
		return "", false
	}
	for name, handle := range w.namespaces {
		id, err := GetNsIdByFd(NsFd(handle))
		if err != nil || id < 0 {
			continue
		}
		if id == link.Attrs().NetNsID {
			return name, true
		}
	}
	return "", false
}

func (w *pathWalk) record(namespace string, link Link, routeMTU int) {
	w.egresses = append(w.egresses, RouteEgress{
		Namespace: namespace,
		Device:    link.Attrs().Name,
		LinkIndex: link.Attrs().Index,
		DeviceMTU: link.Attrs().MTU,
		RouteMTU:  routeMTU,
	})
}

func newPathWalk(ip IP, namespaces map[string]NsHandle) *pathWalk {
	return &pathWalk{
		ip:          ip,
		namespaces:  namespaces,
		visitedHops: map[pathHop]void{},
		visitedNs:   map[string]void{},
	}
}

// GetPathEgressesTo walks the local forwarding path toward ip starting in
// namespace, following the devices that cross into another namespace, so a
// constraint several hops away is not invisible. The empty namespace is the
// caller's own.
func GetPathEgressesTo(namespace string, ip IP) ([]RouteEgress, error) {
	namespaces, err := pathNamespaces()
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, handle := range namespaces {
			_ = handle.Close()
		}
	}()

	walk := newPathWalk(ip, namespaces)
	err = walk.run(namespace)
	if err != nil {
		return nil, err
	}
	return walk.egresses, nil
}

func pathNamespaces() (map[string]NsHandle, error) {
	current, err := GetNs()
	if err != nil {
		return nil, errors.Wrap(err, "failed to get current namespace")
	}

	names, err := GetNamedNsNames()
	if err != nil {
		_ = current.Close()
		return nil, err
	}

	out := map[string]NsHandle{"": current}
	for _, name := range names {
		handle, err := GetNamedNs(name)
		if err != nil {
			continue
		}
		out[name] = handle
	}
	return out, nil
}
