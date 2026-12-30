package shared

// At most one more window per paged source is needed for a deep page. Never
// iterate the skipped conversations or build their full text.
type findLoader func(offset, limit int) ([]FindHit, int, error)
type findGroup struct {
	total int
	items []FindHit
	load  findLoader
	skip  int
}

func (p *FindPage) merge(groups []findGroup, offset, limit int) error {
	total := 0
	for _, g := range groups {
		total += g.total
	}
	if offset >= total {
		return nil
	}
	// Find the number of complete round-robin turns preceding offset.
	lo, hi := 0, offset
	for lo < hi {
		mid := (lo + hi + 1) / 2
		n := 0
		for _, g := range groups {
			n += min(mid, g.total)
		}
		if n <= offset {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	remainder := offset
	for i := range groups {
		g := &groups[i]
		g.skip = min(lo, g.total)
		remainder -= g.skip
	}
	next := 0
	for i := range groups {
		g := &groups[i]
		if remainder > 0 && g.skip < g.total {
			g.skip++
			remainder--
			next = i + 1
		}
		if g.skip >= g.total {
			g.items = nil
			continue
		}
		if g.skip+limit <= len(g.items) || len(g.items) == g.total {
			g.items = g.items[g.skip:]
		} else {
			items, n, err := g.load(g.skip, limit)
			if err != nil {
				return err
			}
			if n != g.total {
				return errConflict
			}
			g.items = items
		}
	}
	for i := next; len(p.Items) < min(limit, total-offset); i++ {
		g := &groups[i%len(groups)]
		if g.skip >= g.total {
			continue
		}
		if len(g.items) == 0 {
			return errConflict
		}
		p.Items = append(p.Items, g.items[0])
		g.items = g.items[1:]
		g.skip++
	}
	if end := offset + len(p.Items); end < total {
		p.NextOffset = end
	}
	return nil
}
