package main

import "encoding/json"

const (
	foodCellSize   = 384
	maxDroppedFood = 512
	maxDeathDrops  = 80
)

type food struct {
	X    int `json:"x"`
	Y    int `json:"y"`
	Mass int `json:"mass"`
	Glow int `json:"glow,omitempty"` // snake color + 1 for crash pellets
	drop uint64
}

func (f food) position() point { return point{float64(f.X), float64(f.Y)} }

type foodCell struct {
	pellets []food
	dirty   bool
}

type foodUpdate struct{ data []byte }

type foodField struct {
	width     int
	cells     []foodCell
	updates   []*foodUpdate
	ambient   int
	nextDrop  uint64
	dropCells []int
}

func (g *foodField) init(size int) {
	g.width = (size + foodCellSize - 1) / foodCellSize
	g.cells = make([]foodCell, g.width*g.width)
}

func (g *foodField) coordinate(value float64) int {
	return min(g.width-1, max(0, int(value)/foodCellSize))
}

func (g *foodField) add(f food, dropped bool) {
	index := g.coordinate(float64(f.Y))*g.width + g.coordinate(float64(f.X))
	if dropped {
		if g.dropCells == nil {
			g.dropCells = make([]int, maxDroppedFood)
		}
		slot := g.nextDrop % maxDroppedFood
		if g.nextDrop >= maxDroppedFood {
			old := &g.cells[g.dropCells[slot]]
			for i, pellet := range old.pellets {
				if pellet.drop == g.nextDrop-maxDroppedFood+1 {
					old.remove(i)
					break
				}
			}
		}
		g.dropCells[slot] = index
		g.nextDrop++
		f.drop = g.nextDrop
	} else {
		g.ambient++
	}
	cell := &g.cells[index]
	cell.pellets = append(cell.pellets, f)
	cell.dirty = true
}

func (c *foodCell) remove(i int) {
	c.pellets[i] = c.pellets[len(c.pellets)-1]
	c.pellets = c.pellets[:len(c.pellets)-1]
	c.dirty = true
}

func (g *foodField) nearby(p point, radius float64, visit func(*foodCell)) {
	left, right := g.coordinate(p.X-radius), g.coordinate(p.X+radius)
	top, bottom := g.coordinate(p.Y-radius), g.coordinate(p.Y+radius)
	for y := top; y <= bottom; y++ {
		for x := left; x <= right; x++ {
			visit(&g.cells[y*g.width+x])
		}
	}
}

func (g *foodField) eat(head point) int {
	const reach = 18
	mass := 0
	g.nearby(head, reach, func(cell *foodCell) {
		for i := 0; i < len(cell.pellets); {
			f := cell.pellets[i]
			if distanceSquared(head, f.position()) < reach*reach {
				mass += f.Mass
				if f.drop == 0 {
					g.ambient--
				}
				cell.remove(i)
			} else {
				i++
			}
		}
	})
	return mass
}

// Copy the update table only when a cell changes. Writers can skip any number
// of frames and still send the current data for every cell they missed.
func (g *foodField) snapshot() []*foodUpdate {
	var updates []*foodUpdate
	for i := range g.cells {
		cell := &g.cells[i]
		if !cell.dirty {
			continue
		}
		if updates == nil {
			updates = make([]*foodUpdate, len(g.cells))
			copy(updates, g.updates)
		}
		data, _ := json.Marshal(struct {
			Type string `json:"type"`
			Cell int    `json:"cell"`
			Food []food `json:"food"`
		}{"food", i, cell.pellets})
		updates[i] = &foodUpdate{data}
		cell.dirty = false
	}
	if updates != nil {
		g.updates = updates
	}
	return g.updates
}
