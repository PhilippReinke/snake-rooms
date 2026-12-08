package main

import "math"

// Anchors are laid down at fixed distances by the head and never moved.
// The first live anchor can be reused as storage once it is past the tail.
type trail struct {
	head     point
	anchors  []point // oldest first
	first    int
	gap      float64
	sequence int
}

func (t *trail) reset(head point, angle float64) {
	*t = trail{head: head, anchors: make([]point, spawnLength)}
	for i := range t.anchors {
		t.anchors[i] = head.advance(angle, -float64((spawnLength-1-i)*bodySpacing))
	}
}

func (t *trail) advance(angle, distance float64) {
	for offset := bodySpacing - t.gap; offset <= distance; offset += bodySpacing {
		if len(t.anchors) == cap(t.anchors) && t.first >= len(t.anchors)/2 {
			t.anchors = t.anchors[:copy(t.anchors, t.anchors[t.first:])]
			t.first = 0
		}
		t.anchors = append(t.anchors, t.head.advance(angle, offset))
		t.sequence++
	}
	t.head = t.head.advance(angle, distance)
	t.gap = math.Mod(t.gap+distance, bodySpacing)
}

func (t *trail) tailPosition(length float64) (int, point) {
	last := len(t.anchors) - 1
	if length < t.gap {
		a := t.anchors[last]
		fraction := length / t.gap
		return last + 1, point{t.head.X + (a.X-t.head.X)*fraction, t.head.Y + (a.Y-t.head.Y)*fraction}
	}
	distance := (length - t.gap) / bodySpacing
	if distance >= float64(last-t.first) {
		return t.first, t.anchors[t.first]
	}
	index := last - int(distance)
	fraction := distance - float64(int(distance))
	a, b := t.anchors[index], t.anchors[index-1]
	return index, point{a.X + (b.X-a.X)*fraction, a.Y + (b.Y-a.Y)*fraction}
}

func (t *trail) trim(length float64) {
	index, _ := t.tailPosition(length)
	// Retain the anchor just beyond the tail for interpolation and growth.
	t.first = max(t.first, index-1)
}

func (t *trail) visibleLength(length float64) float64 {
	return min(length, t.gap+float64(len(t.anchors)-1-t.first)*bodySpacing)
}

func (t *trail) eachPoint(length float64, visit func(point)) {
	if len(t.anchors) == 0 {
		return
	}
	visit(t.head)
	end, tail := t.tailPosition(length)
	for i := len(t.anchors) - 1; i >= end; i-- {
		visit(t.anchors[i])
	}
	visit(tail)
}
