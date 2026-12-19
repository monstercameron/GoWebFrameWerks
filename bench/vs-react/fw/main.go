//go:build js && wasm

package main

import (
	"context"
	"runtime/debug"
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
	ID         int
	idStr      string
	Label      string
	initVal    string
	initActive bool
	val        *rx.Signal[string]
	active     *rx.Signal[bool]
	valGet     func(*rx.Track) string
	classFn    func(*rx.Track) string
	stateFn    func(*rx.Track) string
}

type coreItem struct {
	ID         int
	idStr      string
	initText   string
	updText    string
	stressText string
	Badge      string
	badgeIdx   int
	text       *rx.Signal[string]
	updated    *rx.Signal[bool]
	txtGet     func(*rx.Track) string
	classFn    func(*rx.Track) string
}

type deepNode struct {
	id       string
	label    *rx.Signal[string]
	lblGet   func(*rx.Track) string
	children []*deepNode
}

type contentCard struct {
	ID          int
	idStr       string
	Title       string
	initSummary string
	updSummary  string
	summary     *rx.Signal[string]
	status      *rx.Signal[string]
	summaryGet  func(*rx.Track) string
	statusGet   func(*rx.Track) string
	Meta        string
	tagVariant  int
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
	ID        int
	idStr     string
	initLabel string
	updLabel  string
	label     *rx.Signal[string]
	lblGet    func(*rx.Track) string
}

func buildKrauseRows(count, startID int) []krauseRow {
	rows := make([]krauseRow, count)
	for i := 0; i < count; i++ {
		id := startID + i
		adj := adjectives[(id*7)%len(adjectives)]
		col := colours[(id*11)%len(colours)]
		noun := nouns[(id*13)%len(nouns)]
		lbl := adj + " " + col + " " + noun
		sig := rx.New(lbl)
		rows[i] = krauseRow{
			ID:        id,
			idStr:     strconv.Itoa(id),
			initLabel: lbl,
			updLabel:  lbl + " !!!",
			label:     sig,
			lblGet:    sig.Get,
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
		active := (i & 1) == 0
		valSig := rx.New(val)
		actSig := rx.New(active)
		items[i] = primItem{
			ID:         id,
			idStr:      idStr,
			Label:      "Prim " + idStr,
			initVal:    val,
			initActive: active,
			val:        valSig,
			active:     actSig,
			valGet:     valSig.Get,
			classFn: func(t *rx.Track) string {
				if actSig.Get(t) {
					return "prim-row is-active"
				}
				return "prim-row"
			},
			stateFn: func(t *rx.Track) string {
				if actSig.Get(t) {
					return "on"
				}
				return "off"
			},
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
		txt := "Row " + pad4(id) + " / lane " + strconv.Itoa((id%11)+1) + " / cluster " + strconv.Itoa((id%7)+1)
		txtSig := rx.New(txt)
		updSig := rx.New(false)
		bIdx := id % 5
		items[i] = coreItem{
			ID:         id,
			idStr:      strconv.Itoa(id),
			initText:   txt,
			updText:    txt + " (updated)",
			stressText: txt + " [stress]",
			Badge:      "b-" + strconv.Itoa(bIdx),
			badgeIdx:   bIdx,
			text:       txtSig,
			updated:    updSig,
			txtGet:     txtSig.Get,
			classFn: func(t *rx.Track) string {
				if updSig.Get(t) {
					return "core-row is-updated"
				}
				return "core-row"
			},
		}
	}
	return items
}

func buildDeepTree(depth, maxDepth int, path string, revision int, byID map[string]*deepNode) *deepNode {
	sig := rx.New("Node " + path + " r" + strconv.Itoa(revision))
	n := &deepNode{
		id:     path,
		label:  sig,
		lblGet: sig.Get,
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

func buildContentCards(count int) []contentCard {
	cards := make([]contentCard, count)
	for i := 0; i < count; i++ {
		idStr := strconv.Itoa(i + 1)
		initSummary := "Initial summary for card " + idStr + " exercising nested content blocks."
		updSummary := "Updated summary for card " + idStr + " with deterministic benchmark payload."
		sumSig := rx.New(initSummary)
		statSig := rx.New("draft")
		cards[i] = contentCard{
			ID:          i + 1,
			idStr:       idStr,
			Title:       "Article " + idStr,
			initSummary: initSummary,
			updSummary:  updSummary,
			summary:     sumSig,
			status:      statSig,
			summaryGet:  sumSig.Get,
			statusGet:   statSig.Get,
			Meta:        "Section " + strconv.Itoa((i%4)+1),
			tagVariant:  i % 5,
		}
	}
	return cards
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

var (
	itemDeepNodeClass   h.Item = css.UnsafeExternalClass("deep-node")
	itemDeepLabelClass  h.Item = css.UnsafeExternalClass("deep-label")
	itemEntSectionClass h.Item = css.UnsafeExternalClass("ent-section")
	itemEntTitleClass   h.Item = css.UnsafeExternalClass("ent-title")
	itemEntMetricsClass h.Item = css.UnsafeExternalClass("ent-metrics")
	itemEntMetricClass  h.Item = css.UnsafeExternalClass("ent-metric")
	itemEntRecordClass  h.Item = css.UnsafeExternalClass("ent-record")
	itemEntRecNameClass h.Item = css.UnsafeExternalClass("ent-rec-name")
	itemPrimLabelClass  h.Item = css.UnsafeExternalClass("prim-label")
	itemPrimValClass    h.Item = css.UnsafeExternalClass("prim-val")
	itemCoreTextClass   h.Item = css.UnsafeExternalClass("core-text")
	itemCoreBadgeClass  h.Item = css.UnsafeExternalClass("core-badge")
	itemCardClass       h.Item = css.UnsafeExternalClass("content-card")
	itemCardHeadClass   h.Item = css.UnsafeExternalClass("card-head")
	itemCardTitleClass  h.Item = css.UnsafeExternalClass("card-title")
	itemCardStatusClass h.Item = css.UnsafeExternalClass("card-status")
	itemCardSummClass   h.Item = css.UnsafeExternalClass("card-summary")
	itemCardMetaClass   h.Item = css.UnsafeExternalClass("card-meta")
	itemKrauseCol1Class h.Item = css.UnsafeExternalClass("col-md-1")
	itemKrauseCol4Class h.Item = css.UnsafeExternalClass("col-md-4")
)

func renderDeepTreeNode(n *deepNode) h.Node {
	idAttr := h.Data("data-node-id", n.id)
	lbl := h.Span(
		itemDeepLabelClass,
		h.BindText(n.lblGet),
	)
	if len(n.children) == 0 {
		return h.Div(itemDeepNodeClass, idAttr, lbl)
	}
	if len(n.children) == 2 {
		return h.Div(itemDeepNodeClass, idAttr, lbl, renderDeepTreeNode(n.children[0]), renderDeepTreeNode(n.children[1]))
	}
	items := make([]h.Item, 0, 3+len(n.children))
	items = append(items, itemDeepNodeClass, idAttr, lbl)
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
			itemEntSectionClass,
			h.Data("section-id", sec.id),
			h.H4(itemEntTitleClass, h.T(sec.title)),
		)
		for j := range sec.records {
			rec := &sec.records[j]
			metNodes := make([]h.Item, 0, 1+len(rec.metrics))
			metNodes = append(metNodes, itemEntMetricsClass)
			for k := range rec.metrics {
				m := &rec.metrics[k]
				sig := m.label
				metNodes = append(metNodes, h.Span(
					itemEntMetricClass,
					h.Data("metric-id", m.id),
					h.BindText(sig.Get),
				))
			}
			recNodes = append(recNodes, h.Div(
				itemEntRecordClass,
				h.Data("record-id", rec.id),
				h.Span(itemEntRecNameClass, h.T(rec.name)),
				h.Div(metNodes...),
			))
		}
		secNodes = append(secNodes, h.Section(recNodes...))
	}
	return h.Div(secNodes...)
}

func main() {
	debug.SetGCPercent(800)
	modeSig := rx.New("empty")

	primInitial := buildPrimitiveItems(200, 1, "")
	primInitial150 := primInitial[:150]
	primExtra50 := buildPrimitiveItems(50, 201, "")
	primUpdatedVals := make([]string, 200)
	for i := 0; i < 200; i++ {
		primUpdatedVals[i] = "v-" + strconv.Itoa(i+1) + "-u1"
	}
	primList := rx.NewKeyedListEqual(nil, func(it primItem) int { return it.ID }, func(a, b primItem) bool { return a.ID == b.ID })

	coreInitial := buildCoreItems(200, 1)
	coreExtra100 := buildCoreItems(100, 201)
	coreFiltered := make([]coreItem, 0, 66)
	for _, it := range coreInitial {
		if it.ID%3 == 0 {
			coreFiltered = append(coreFiltered, it)
		}
	}
	coreList := rx.NewKeyedListEqual(nil, func(it coreItem) int { return it.ID }, func(a, b coreItem) bool { return a.ID == b.ID })
	coreRefresh := rx.New("0")

	deepByID := make(map[string]*deepNode, 255)
	deepRoot := buildDeepTree(0, 7, "0", 1, deepByID)
	deepMidNode := deepByID["0.1.0"]
	deepLeafNode := deepByID["0.1.0.1.1.0.1"]

	contentInitial := buildContentCards(60)
	contentList := rx.NewKeyedListEqual(nil, func(c contentCard) int { return c.ID }, func(a, b contentCard) bool { return a.ID == b.ID })

	staticTagPerf := h.Span(css.UnsafeExternalClass("card-tag"), h.T("perf"))
	staticTagDom := h.Span(css.UnsafeExternalClass("card-tag"), h.T("dom"))
	var staticCardTagDivs [5]h.Node
	for i := 0; i < 5; i++ {
		staticCardTagDivs[i] = h.Div(
			css.UnsafeExternalClass("card-tags"),
			staticTagPerf,
			staticTagDom,
			h.Span(css.UnsafeExternalClass("card-tag"), h.T("t-"+strconv.Itoa(i))),
		)
	}

	entSections, entTargetMetric, entTargetInit := buildEnterpriseDashboard()

	krause1k := buildKrauseRows(1000, 1)
	krauseNext1k := buildKrauseRows(1000, 1001)
	krauseList := rx.NewKeyedListEqual(nil, func(r krauseRow) int { return r.ID }, func(a, b krauseRow) bool { return a.ID == b.ID })
	krauseSelected := rx.New(0)

	var staticCoreBadges [5]h.Node
	for i := 0; i < 5; i++ {
		staticCoreBadges[i] = h.Span(itemCoreBadgeClass, h.T("b-"+strconv.Itoa(i)))
	}

	staticKrauseRemoveTd := h.Td(
		css.UnsafeExternalClass("col-md-1"),
		h.A(h.Span(
			css.UnsafeExternalClass("remove-icon"),
			h.Aria("hidden", "true"),
			h.T("x"),
		)),
	)
	staticKrauseEmptyTd := h.Td(css.UnsafeExternalClass("col-md-6"))

	err := app.Mount("#app", func(ctx context.Context) h.Node {
		return h.Div(
			h.ID("bench-root"),
			h.Switch(
				modeSig.Get,
				h.Case("primitive", func(_ context.Context) h.Node {
					return h.Div(
						css.UnsafeExternalClass("prim-list"),
						h.Data("data-view", "primitive"),
						h.For(primList, func(_ context.Context, item rx.Read[primItem], _ rx.Read[int]) h.Node {
							it := item.Peek()
							return h.Div(
								h.BindAttr("class", it.classFn),
								h.Data("data-id", it.idStr),
								h.BindAttr("data-state", it.stateFn),
								h.Span(
									itemPrimLabelClass,
									h.T(it.Label),
								),
								h.Span(
									itemPrimValClass,
									h.BindText(it.valGet),
								),
							)
						}),
					)
				}),
				h.Case("core", func(_ context.Context) h.Node {
					return h.Div(
						css.UnsafeExternalClass("core-list"),
						h.Data("data-view", "core"),
						h.BindAttr("data-refresh", coreRefresh.Get),
						h.For(coreList, func(_ context.Context, item rx.Read[coreItem], _ rx.Read[int]) h.Node {
							it := item.Peek()
							return h.Div(
								h.BindAttr("class", it.classFn),
								h.Data("data-id", it.idStr),
								h.Span(
									itemCoreTextClass,
									h.BindText(it.txtGet),
								),
								staticCoreBadges[it.badgeIdx],
							)
						}),
					)
				}),
				h.Case("deep", func(_ context.Context) h.Node {
					return h.Div(
						css.UnsafeExternalClass("deep-root"),
						h.Data("data-view", "deep"),
						renderDeepTreeNode(deepRoot),
					)
				}),
				h.Case("content", func(_ context.Context) h.Node {
					return h.Div(
						css.UnsafeExternalClass("content-grid"),
						h.Data("data-view", "content"),
						h.For(contentList, func(_ context.Context, item rx.Read[contentCard], _ rx.Read[int]) h.Node {
							c := item.Peek()
							return h.Article(
								itemCardClass,
								h.Data("data-card-id", c.idStr),
								h.Header(
									itemCardHeadClass,
									h.H3(
										itemCardTitleClass,
										h.T(c.Title),
									),
									h.Span(
										itemCardStatusClass,
										h.BindAttr("data-status", c.statusGet),
										h.BindText(c.statusGet),
									),
								),
								h.P(
									itemCardSummClass,
									h.BindText(c.summaryGet),
								),
								h.Div(
									itemCardMetaClass,
									h.T(c.Meta),
								),
								staticCardTagDivs[c.tagVariant],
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
						h.Data("data-view", "krause"),
						h.Tbody(
							h.For(krauseList, func(_ context.Context, item rx.Read[krauseRow], _ rx.Read[int]) h.Node {
								r := item.Peek()
								rowID := r.ID
								return h.Tr(
									h.BindAttr("class", func(t *rx.Track) string {
										if sel.Is(t, rowID) {
											return "danger"
										}
										return ""
									}),
									h.Data("data-row-id", r.idStr),
									h.Td(itemKrauseCol1Class, h.T(r.idStr)),
									h.Td(
										itemKrauseCol4Class,
										h.A(h.BindText(r.lblGet)),
									),
									staticKrauseRemoveTd,
									staticKrauseEmptyTd,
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
				rx.Batch(mountCtx, func() {
					modeSig.Set("primitive")
					for i := range primInitial {
						primInitial[i].val.Set(primInitial[i].initVal)
						primInitial[i].active.Set(primInitial[i].initActive)
					}
					primList.SetAll(primInitial)
				})
			case "core-list-render":
				rx.Batch(mountCtx, func() {
					modeSig.Set("empty")
					coreRefresh.Set("0")
					for i := range coreInitial {
						coreInitial[i].text.Set(coreInitial[i].initText)
						coreInitial[i].updated.Set(false)
					}
					coreList.SetAll(coreInitial)
				})
			case "core-update", "core-append", "core-filter", "core-refresh", "core-stress-update":
				rx.Batch(mountCtx, func() {
					modeSig.Set("core")
					coreRefresh.Set("1")
					for i := range coreInitial {
						coreInitial[i].text.Set(coreInitial[i].initText)
						coreInitial[i].updated.Set(false)
					}
					coreList.SetAll(coreInitial)
				})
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
				rx.Batch(mountCtx, func() {
					modeSig.Set("empty")
					for i := range contentInitial {
						contentInitial[i].summary.Set(contentInitial[i].initSummary)
						contentInitial[i].status.Set("draft")
					}
					contentList.SetAll(contentInitial)
				})
			case "content-update":
				rx.Batch(mountCtx, func() {
					modeSig.Set("content")
					for i := range contentInitial {
						contentInitial[i].summary.Set(contentInitial[i].initSummary)
						contentInitial[i].status.Set("draft")
					}
					contentList.SetAll(contentInitial)
				})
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
				rx.Batch(mountCtx, func() {
					modeSig.Set("krause")
					krauseSelected.Set(0)
					for i := 0; i < 1000; i += 10 {
						krause1k[i].label.Set(krause1k[i].initLabel)
					}
					krauseList.SetAll(krause1k)
				})
			}
			return nil
		})

		runFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			name := args[0].String()
			switch name {
			case "primitive-text-update":
				rx.Batch(mountCtx, func() {
					for i := range primInitial {
						primInitial[i].val.Set(primUpdatedVals[i])
					}
				})
			case "primitive-attribute-update":
				rx.Batch(mountCtx, func() {
					for i := range primInitial {
						primInitial[i].active.Set(!primInitial[i].initActive)
					}
				})
			case "primitive-append":
				rx.Batch(mountCtx, func() {
					primList.Append(primExtra50...)
				})
			case "primitive-remove":
				rx.Batch(mountCtx, func() {
					primList.SetAll(primInitial150)
				})

			case "core-list-render":
				rx.Batch(mountCtx, func() {
					coreRefresh.Set("1")
					modeSig.Set("core")
				})
			case "core-update":
				rx.Batch(mountCtx, func() {
					coreRefresh.Set("2")
					for i := 0; i < 50; i++ {
						coreInitial[i].text.Set(coreInitial[i].updText)
						coreInitial[i].updated.Set(true)
					}
				})
			case "core-append":
				rx.Batch(mountCtx, func() {
					coreRefresh.Set("2")
					coreList.Append(coreExtra100...)
				})
			case "core-filter":
				rx.Batch(mountCtx, func() {
					coreRefresh.Set("2")
					coreList.SetAll(coreFiltered)
				})
			case "core-refresh":
				coreRefresh.Set("2")
			case "core-stress-update":
				rx.Batch(mountCtx, func() {
					coreRefresh.Set("2")
					for i := 0; i < 200; i += 2 {
						coreInitial[i].text.Set(coreInitial[i].stressText)
						coreInitial[i].updated.Set(true)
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
					for i := range contentInitial {
						contentInitial[i].summary.Set(contentInitial[i].updSummary)
						contentInitial[i].status.Set("published")
					}
				})

			case "enterprise-subtree-update":
				entTargetMetric.Set("M1:999")

			case "krause-create-1k":
				rx.Batch(mountCtx, func() {
					krauseList.SetAll(krause1k)
				})
			case "krause-replace-1k":
				rx.Batch(mountCtx, func() {
					krauseList.SetAll(krauseNext1k)
				})
			case "krause-update-10th":
				rx.Batch(mountCtx, func() {
					for i := 0; i < 1000; i += 10 {
						krause1k[i].label.Set(krause1k[i].updLabel)
					}
				})
			case "krause-select-row":
				krauseSelected.Set(krause1k[500].ID)
			case "krause-swap-rows":
				krauseList.Swap(1, 998)
			case "krause-remove-row":
				rx.Batch(mountCtx, func() {
					krauseList.RemoveKey(krause1k[500].ID)
				})
			case "krause-clear-1k":
				rx.Batch(mountCtx, func() {
					krauseList.Clear()
				})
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
