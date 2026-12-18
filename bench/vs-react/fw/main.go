//go:build js && wasm

package main

import (
	"context"
	"strconv"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	adjectives = [...]string{
		"pretty", "large", "big", "small", "tall", "short", "long", "handsome",
		"plain", "quaint", "clean", "elegant", "easy", "angry", "crazy", "helpful",
		"mushy", "odd", "unsightly", "adorable", "important", "inexpensive",
		"cheap", "expensive", "fancy",
	}
	colours = [...]string{
		"red", "yellow", "blue", "green", "pink", "brown", "purple", "brown",
		"white", "black", "orange",
	}
	nouns = [...]string{
		"table", "chair", "house", "bbq", "desk", "car", "pony", "cookie",
		"sandwich", "burger", "pizza", "mouse", "keyboard",
	}
)

type primItem struct {
	ID     int
	Label  string
	Val    string
	Active bool
}

type coreItem struct {
	ID      int
	Text    string
	Badge   string
	Updated bool
}

type deepNode struct {
	id       string
	label    *rx.Signal[string]
	children []*deepNode
}

type contentCard struct {
	ID      int
	Title   string
	Summary string
	Status  string
	Meta    string
	Tags    []string
}

type entMetric struct {
	id    string
	label *rx.Signal[string]
}

type entRecord struct {
	id      string
	name    string
	metrics []entMetric
}

type entSection struct {
	id      string
	title   string
	records []entRecord
}

type krauseRow struct {
	ID    int
	Label string
}

func buildKrauseRows(count, startID int) []krauseRow {
	rows := make([]krauseRow, count)
	for i := 0; i < count; i++ {
		id := startID + i
		adj := adjectives[(id*7)%len(adjectives)]
		col := colours[(id*11)%len(colours)]
		noun := nouns[(id*13)%len(nouns)]
		rows[i] = krauseRow{
			ID:    id,
			Label: adj + " " + col + " " + noun,
		}
	}
	return rows
}

func buildPrimitiveItems(count, startID int, suffix string) []primItem {
	items := make([]primItem, count)
	for i := 0; i < count; i++ {
		id := startID + i
		idStr := strconv.Itoa(id)
		val := "v-" + idStr
		if suffix != "" {
			val += "-" + suffix
		}
		items[i] = primItem{
			ID:     id,
			Label:  "Prim " + idStr,
			Val:    val,
			Active: (i & 1) == 0,
		}
	}
	return items
}

func pad4(n int) string {
	s := strconv.Itoa(n)
	switch len(s) {
	case 1:
		return "000" + s
	case 2:
		return "00" + s
	case 3:
		return "0" + s
	default:
		return s
	}
}

func buildCoreItems(count, startID int) []coreItem {
	items := make([]coreItem, count)
	for i := 0; i < count; i++ {
		id := startID + i
		items[i] = coreItem{
			ID:    id,
			Text:  "Row " + pad4(id) + " / lane " + strconv.Itoa((id%11)+1) + " / cluster " + strconv.Itoa((id%7)+1),
			Badge: "b-" + strconv.Itoa(id%5),
		}
	}
	return items
}

func buildDeepTree(depth, maxDepth int, path string, revision int, byID map[string]*deepNode) *deepNode {
	n := &deepNode{
		id:    path,
		label: rx.New("Node " + path + " r" + strconv.Itoa(revision)),
	}
	byID[path] = n
	if depth < maxDepth {
		n.children = []*deepNode{
			buildDeepTree(depth+1, maxDepth, path+".0", revision, byID),
			buildDeepTree(depth+1, maxDepth, path+".1", revision, byID),
		}
	}
	return n
}

func buildContentCards(count int, updated bool) []contentCard {
	cards := make([]contentCard, count)
	for i := 0; i < count; i++ {
		idStr := strconv.Itoa(i + 1)
		summary := "Initial summary for card " + idStr + " exercising nested content blocks."
		status := "draft"
		if updated {
			summary = "Updated summary for card " + idStr + " with deterministic benchmark payload."
			status = "published"
		}
		cards[i] = contentCard{
			ID:      i + 1,
			Title:   "Article " + idStr,
			Summary: summary,
			Status:  status,
			Meta:    "Section " + strconv.Itoa((i%4)+1),
			Tags:    []string{"perf", "dom", "t-" + strconv.Itoa(i%5)},
		}
	}
	return cards
}

func contentCardEqual(a, b contentCard) bool {
	return a.ID == b.ID &&
		a.Title == b.Title &&
		a.Summary == b.Summary &&
		a.Status == b.Status &&
		a.Meta == b.Meta
}

func buildEnterpriseDashboard() ([]entSection, *rx.Signal[string], string) {
	sections := make([]entSection, 8)
	var targetSig *rx.Signal[string]
	var targetInit string
	for s := 0; s < 8; s++ {
		sStr := strconv.Itoa(s)
		records := make([]entRecord, 6)
		for r := 0; r < 6; r++ {
			rStr := strconv.Itoa(r)
			metrics := make([]entMetric, 7)
			for m := 0; m < 7; m++ {
				mStr := strconv.Itoa(m)
				lbl := "M" + mStr + ":" + strconv.Itoa((s*17+r*7+m)%100)
				sig := rx.New(lbl)
				if s == 3 && r == 2 && m == 1 {
					targetSig = sig
					targetInit = lbl
				}
				metrics[m] = entMetric{
					id:    "m-" + sStr + "-" + rStr + "-" + mStr,
					label: sig,
				}
			}
			records[r] = entRecord{
				id:      "r-" + sStr + "-" + rStr,
				name:    "Record " + sStr + "-" + rStr,
				metrics: metrics,
			}
		}
		sections[s] = entSection{
			id:      "s-" + sStr,
			title:   "Section " + strconv.Itoa(s+1),
			records: records,
		}
	}
	return sections, targetSig, targetInit
}

func renderDeepTreeNode(n *deepNode) h.Node {
	items := make([]h.Item, 0, 3+len(n.children))
	items = append(items,
		css.UnsafeExternalClass("deep-node"),
		h.Data("node-id", n.id),
		h.Span(
			css.UnsafeExternalClass("deep-label"),
			h.BindText(func(t *rx.Track) string { return n.label.Get(t) }),
		),
	)
	for _, ch := range n.children {
		items = append(items, renderDeepTreeNode(ch))
	}
	return h.Div(items...)
}

func renderEnterpriseView(sections []entSection) h.Node {
	secNodes := make([]h.Item, 0, 2+len(sections))
	secNodes = append(secNodes,
		css.UnsafeExternalClass("ent-dashboard"),
		h.Data("view", "enterprise"),
	)
	for i := range sections {
		sec := &sections[i]
		recNodes := make([]h.Item, 0, 3+len(sec.records))
		recNodes = append(recNodes,
			css.UnsafeExternalClass("ent-section"),
			h.Data("section-id", sec.id),
			h.H4(css.UnsafeExternalClass("ent-title"), h.T(sec.title)),
		)
		for j := range sec.records {
			rec := &sec.records[j]
			metNodes := make([]h.Item, 0, 1+len(rec.metrics))
			metNodes = append(metNodes, css.UnsafeExternalClass("ent-metrics"))
			for k := range rec.metrics {
				m := &rec.metrics[k]
				sig := m.label
				metNodes = append(metNodes, h.Span(
					css.UnsafeExternalClass("ent-metric"),
					h.Data("metric-id", m.id),
					h.BindText(func(t *rx.Track) string { return sig.Get(t) }),
				))
			}
			recNodes = append(recNodes, h.Div(
				css.UnsafeExternalClass("ent-record"),
				h.Data("record-id", rec.id),
				h.Span(css.UnsafeExternalClass("ent-rec-name"), h.T(rec.name)),
				h.Div(metNodes...),
			))
		}
		secNodes = append(secNodes, h.Section(recNodes...))
	}
	return h.Div(secNodes...)
}

func main() {
	modeSig := rx.New("empty")

	primInitial := buildPrimitiveItems(200, 1, "")
	primInitial150 := primInitial[:150]
	primExtra50 := buildPrimitiveItems(50, 201, "")
	primUpdatedVals := make([]string, 201)
	for i := 1; i <= 200; i++ {
		primUpdatedVals[i] = "v-" + strconv.Itoa(i) + "-u1"
	}
	primList := rx.NewKeyedList(nil, func(it primItem) int { return it.ID })

	coreInitial := buildCoreItems(200, 1)
	coreExtra100 := buildCoreItems(100, 201)
	coreFiltered := make([]coreItem, 0, 66)
	for _, it := range coreInitial {
		if it.ID%3 == 0 {
			coreFiltered = append(coreFiltered, it)
		}
	}
	coreList := rx.NewKeyedList(nil, func(it coreItem) int { return it.ID })
	coreRefresh := rx.New(0)

	deepByID := make(map[string]*deepNode, 255)
	deepRoot := buildDeepTree(0, 7, "0", 1, deepByID)
	deepMidNode := deepByID["0.1.0"]
	deepLeafNode := deepByID["0.1.0.1.1.0.1"]

	contentInitial := buildContentCards(60, false)
	contentUpdated := buildContentCards(60, true)
	contentList := rx.NewKeyedListEqual(nil, func(c contentCard) int { return c.ID }, contentCardEqual)

	entSections, entTargetMetric, entTargetInit := buildEnterpriseDashboard()

	krause1k := buildKrauseRows(1000, 1)
	krauseNext1k := buildKrauseRows(1000, 1001)
	krauseList := rx.NewKeyedList(nil, func(r krauseRow) int { return r.ID })
	krauseSelected := rx.New(0)

	err := app.Mount("#app", func(ctx context.Context) h.Node {
		return h.Div(
			h.ID("bench-root"),
			h.Switch(
				modeSig.Get,
				h.Case("primitive", func(_ context.Context) h.Node {
					return h.Div(
						css.UnsafeExternalClass("prim-list"),
						h.Data("view", "primitive"),
						h.For(primList, func(_ context.Context, item rx.Read[primItem], _ rx.Read[int]) h.Node {
							idStr := strconv.Itoa(item.Peek().ID)
							return h.Div(
								h.BindAttr("class", func(t *rx.Track) string {
									if item.Get(t).Active {
										return "prim-row is-active"
									}
									return "prim-row"
								}),
								h.Data("id", idStr),
								h.BindAttr("data-state", func(t *rx.Track) string {
									if item.Get(t).Active {
										return "on"
									}
									return "off"
								}),
								h.Span(
									css.UnsafeExternalClass("prim-label"),
									h.BindText(func(t *rx.Track) string { return item.Get(t).Label }),
								),
								h.Span(
									css.UnsafeExternalClass("prim-val"),
									h.BindText(func(t *rx.Track) string { return item.Get(t).Val }),
								),
							)
						}),
					)
				}),
				h.Case("core", func(_ context.Context) h.Node {
					return h.Div(
						css.UnsafeExternalClass("core-list"),
						h.Data("view", "core"),
						h.BindAttr("data-refresh", func(t *rx.Track) string {
							return strconv.Itoa(coreRefresh.Get(t))
						}),
						h.For(coreList, func(_ context.Context, item rx.Read[coreItem], _ rx.Read[int]) h.Node {
							idStr := strconv.Itoa(item.Peek().ID)
							return h.Div(
								h.BindAttr("class", func(t *rx.Track) string {
									if item.Get(t).Updated {
										return "core-row is-updated"
									}
									return "core-row"
								}),
								h.Data("id", idStr),
								h.Span(
									css.UnsafeExternalClass("core-text"),
									h.BindText(func(t *rx.Track) string { return item.Get(t).Text }),
								),
								h.Span(
									css.UnsafeExternalClass("core-badge"),
									h.BindText(func(t *rx.Track) string { return item.Get(t).Badge }),
								),
							)
						}),
					)
				}),
				h.Case("deep", func(_ context.Context) h.Node {
					return h.Div(
						css.UnsafeExternalClass("deep-root"),
						h.Data("view", "deep"),
						renderDeepTreeNode(deepRoot),
					)
				}),
				h.Case("content", func(_ context.Context) h.Node {
					return h.Div(
						css.UnsafeExternalClass("content-grid"),
						h.Data("view", "content"),
						h.For(contentList, func(_ context.Context, item rx.Read[contentCard], _ rx.Read[int]) h.Node {
							initCard := item.Peek()
							idStr := strconv.Itoa(initCard.ID)
							tagNodes := make([]h.Item, 0, len(initCard.Tags)+1)
							tagNodes = append(tagNodes, css.UnsafeExternalClass("card-tags"))
							for _, tag := range initCard.Tags {
								tagNodes = append(tagNodes, h.Span(css.UnsafeExternalClass("card-tag"), h.T(tag)))
							}
							return h.Article(
								css.UnsafeExternalClass("content-card"),
								h.Data("card-id", idStr),
								h.Header(
									css.UnsafeExternalClass("card-head"),
									h.H3(
										css.UnsafeExternalClass("card-title"),
										h.BindText(func(t *rx.Track) string { return item.Get(t).Title }),
									),
									h.Span(
										css.UnsafeExternalClass("card-status"),
										h.BindAttr("data-status", func(t *rx.Track) string { return item.Get(t).Status }),
										h.BindText(func(t *rx.Track) string { return item.Get(t).Status }),
									),
								),
								h.P(
									css.UnsafeExternalClass("card-summary"),
									h.BindText(func(t *rx.Track) string { return item.Get(t).Summary }),
								),
								h.Div(
									css.UnsafeExternalClass("card-meta"),
									h.BindText(func(t *rx.Track) string { return item.Get(t).Meta }),
								),
								h.Div(tagNodes...),
							)
						}),
					)
				}),
				h.Case("enterprise", func(_ context.Context) h.Node {
					return renderEnterpriseView(entSections)
				}),
				h.Case("krause", func(branchCtx context.Context) h.Node {
					sel := rx.NewSelector(branchCtx, krauseSelected.Get)
					return h.Table(
						css.UnsafeExternalClass("krause-table"),
						h.Data("view", "krause"),
						h.Tbody(
							h.For(krauseList, func(_ context.Context, item rx.Read[krauseRow], _ rx.Read[int]) h.Node {
								rowID := item.Peek().ID
								idStr := strconv.Itoa(rowID)
								return h.Tr(
									h.BindAttr("class", func(t *rx.Track) string {
										if sel.Is(t, rowID) {
											return "danger"
										}
										return ""
									}),
									h.Data("row-id", idStr),
									h.Td(css.UnsafeExternalClass("col-md-1"), h.T(idStr)),
									h.Td(
										css.UnsafeExternalClass("col-md-4"),
										h.A(h.BindText(func(t *rx.Track) string { return item.Get(t).Label })),
									),
									h.Td(
										css.UnsafeExternalClass("col-md-1"),
										h.A(h.Span(
											css.UnsafeExternalClass("remove-icon"),
											h.Aria("hidden", "true"),
											h.T("x"),
										)),
									),
									h.Td(css.UnsafeExternalClass("col-md-6")),
								)
							}),
						),
					)
				}),
				h.Default[string](func(_ context.Context) h.Node {
					return h.Div(h.Data("view", "empty"))
				}),
			),
		)
	}, app.WithOnMount(func(mountCtx context.Context) {
		setupFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			name := args[0].String()
			switch name {
			case "primitive-text-update", "primitive-attribute-update", "primitive-append", "primitive-remove":
				modeSig.Set("primitive")
				primList.SetAll(primInitial)
			case "core-list-render":
				modeSig.Set("empty")
				coreRefresh.Set(0)
				coreList.SetAll(coreInitial)
			case "core-update", "core-append", "core-filter", "core-refresh", "core-stress-update":
				modeSig.Set("core")
				coreRefresh.Set(1)
				coreList.SetAll(coreInitial)
			case "deep-render":
				rx.Batch(mountCtx, func() {
					modeSig.Set("empty")
					deepMidNode.label.Set("Node 0.1.0 r1")
					deepLeafNode.label.Set("Node 0.1.0.1.1.0.1 r1")
				})
			case "deep-update", "deep-refresh":
				rx.Batch(mountCtx, func() {
					modeSig.Set("deep")
					deepMidNode.label.Set("Node 0.1.0 r1")
					deepLeafNode.label.Set("Node 0.1.0.1.1.0.1 r1")
				})
			case "content-render":
				modeSig.Set("empty")
				contentList.SetAll(contentInitial)
			case "content-update":
				modeSig.Set("content")
				contentList.SetAll(contentInitial)
			case "enterprise-subtree-update":
				rx.Batch(mountCtx, func() {
					modeSig.Set("enterprise")
					entTargetMetric.Set(entTargetInit)
				})
			case "krause-create-1k":
				rx.Batch(mountCtx, func() {
					modeSig.Set("krause")
					krauseSelected.Set(0)
					krauseList.Clear()
				})
			case "krause-replace-1k", "krause-update-10th", "krause-select-row", "krause-swap-rows", "krause-remove-row", "krause-clear-1k":
				modeSig.Set("krause")
				krauseSelected.Set(0)
				krauseList.SetAll(krause1k)
			}
			return nil
		})

		runFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			name := args[0].String()
			switch name {
			case "primitive-text-update":
				rx.Batch(mountCtx, func() {
					for i := 1; i <= 200; i++ {
						v := primUpdatedVals[i]
						primList.UpdateKey(i, func(it *primItem) {
							it.Val = v
						})
					}
				})
			case "primitive-attribute-update":
				rx.Batch(mountCtx, func() {
					for i := 1; i <= 200; i++ {
						primList.UpdateKey(i, func(it *primItem) {
							it.Active = !it.Active
						})
					}
				})
			case "primitive-append":
				primList.Append(primExtra50...)
			case "primitive-remove":
				primList.SetAll(primInitial150)

			case "core-list-render":
				rx.Batch(mountCtx, func() {
					coreRefresh.Set(1)
					modeSig.Set("core")
				})
			case "core-update":
				rx.Batch(mountCtx, func() {
					coreRefresh.Set(2)
					for i := 1; i <= 50; i++ {
						coreList.UpdateKey(i, func(it *coreItem) {
							it.Text += " (updated)"
							it.Updated = true
						})
					}
				})
			case "core-append":
				rx.Batch(mountCtx, func() {
					coreRefresh.Set(2)
					coreList.Append(coreExtra100...)
				})
			case "core-filter":
				rx.Batch(mountCtx, func() {
					coreRefresh.Set(2)
					coreList.SetAll(coreFiltered)
				})
			case "core-refresh":
				coreRefresh.Set(2)
			case "core-stress-update":
				rx.Batch(mountCtx, func() {
					coreRefresh.Set(2)
					for i := 0; i < 200; i += 2 {
						id := i + 1
						coreList.UpdateKey(id, func(it *coreItem) {
							it.Text += " [stress]"
							it.Updated = true
						})
					}
				})

			case "deep-render":
				modeSig.Set("deep")
			case "deep-update":
				rx.Batch(mountCtx, func() {
					deepMidNode.label.Set("Node 0.1.0 r2 updated")
					deepLeafNode.label.Set("Node 0.1.0.1.1.0.1 r2 updated")
				})
			case "deep-refresh":
				rx.Batch(mountCtx, func() {
					deepRoot.label.Set("Node 0 r1")
				})

			case "content-render":
				modeSig.Set("content")
			case "content-update":
				rx.Batch(mountCtx, func() {
					for i := 0; i < 60; i++ {
						u := contentUpdated[i]
						contentList.UpdateKey(u.ID, func(c *contentCard) {
							c.Summary = u.Summary
							c.Status = u.Status
						})
					}
				})

			case "enterprise-subtree-update":
				entTargetMetric.Set("M1:999")

			case "krause-create-1k":
				krauseList.SetAll(krause1k)
			case "krause-replace-1k":
				krauseList.SetAll(krauseNext1k)
			case "krause-update-10th":
				rx.Batch(mountCtx, func() {
					for i := 0; i < 1000; i += 10 {
						id := krause1k[i].ID
						krauseList.UpdateKey(id, func(r *krauseRow) {
							r.Label += " !!!"
						})
					}
				})
			case "krause-select-row":
				krauseSelected.Set(krause1k[500].ID)
			case "krause-swap-rows":
				krauseList.Swap(1, 998)
			case "krause-remove-row":
				krauseList.RemoveKey(krause1k[500].ID)
			case "krause-clear-1k":
				krauseList.Clear()
			}
			return nil
		})

		g := js.Global()
		bridge := g.Get("Object").New()
		bridge.Set("setup", setupFn)
		bridge.Set("run", runFn)
		g.Set("__FW_BENCH__", bridge)
		if readyFn := g.Get("__FW_BENCH_READY__"); readyFn.Type() == js.TypeFunction {
			readyFn.Invoke()
		}
	}))
	if err != nil {
		panic(err)
	}
}
