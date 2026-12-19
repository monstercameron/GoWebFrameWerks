//go:build js && wasm && fwdev

package devtools

import (
	"strconv"
	"syscall/js"
)

func (ov *devOverlay) renderLifetimesTab(doc, content js.Value, lifetimes []OwnerLifetimeSnapshot) {
	totalCleanups := 0
	suspectCount := 0
	for _, lt := range lifetimes {
		totalCleanups += lt.CleanupCount
		if lt.LeakSuspect {
			suspectCount++
		}
	}

	suspectAccent := "#34d399"
	if suspectCount > 0 {
		suspectAccent = "#fb7185"
	}

	// Summary bar: live owners, active cleanups, leak suspects.
	summary := doc.Call("createElement", "div")
	setStyles(summary, [][2]string{
		{"display", "grid"},
		{"grid-template-columns", "repeat(3, minmax(0, 1fr))"},
		{"gap", "6px"},
	})
	summary.Call("appendChild", createMetricCard(doc, "Live Owners", strconv.Itoa(len(lifetimes)), "#38bdf8"))
	summary.Call("appendChild", createMetricCard(doc, "Cleanups", strconv.Itoa(totalCleanups), "#f59e0b"))
	summary.Call("appendChild", createMetricCard(doc, "Leak Suspects", strconv.Itoa(suspectCount), suspectAccent))
	content.Call("appendChild", summary)

	content.Call("appendChild", createSectionTitle(doc, "Active Owner Lifetimes"))
	if len(lifetimes) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No live owners tracked yet."))
		return
	}

	tableWrap := doc.Call("createElement", "div")
	setStyles(tableWrap, [][2]string{
		{"overflow-x", "auto"},
		{"border", "1px solid #334155"},
		{"border-radius", "6px"},
		{"background", "#0f172a"},
	})

	table := doc.Call("createElement", "table")
	setStyles(table, [][2]string{
		{"width", "100%"},
		{"border-collapse", "collapse"},
		{"font-size", "10px"},
		{"text-align", "left"},
	})

	thead := doc.Call("createElement", "thead")
	headRow := doc.Call("createElement", "tr")
	setStyles(headRow, [][2]string{
		{"background", "#1e293b"},
		{"border-bottom", "1px solid #334155"},
	})
	headers := []string{"ID", "Label", "Age", "Cleanups", "Sites"}
	for _, h := range headers {
		th := doc.Call("createElement", "th")
		th.Set("textContent", h)
		setStyles(th, [][2]string{
			{"padding", "4px 6px"},
			{"color", "#94a3b8"},
			{"font-weight", "600"},
			{"white-space", "nowrap"},
		})
		headRow.Call("appendChild", th)
	}
	thead.Call("appendChild", headRow)
	table.Call("appendChild", thead)

	tbody := doc.Call("createElement", "tbody")
	const maxOverlayLifetimeRows = 50
	limit := len(lifetimes)
	if limit > maxOverlayLifetimeRows {
		limit = maxOverlayLifetimeRows
	}
	for _, lt := range lifetimes[:limit] {
		tr := doc.Call("createElement", "tr")
		rowStyles := [][2]string{
			{"border-bottom", "1px solid #1e293b"},
		}
		if lt.LeakSuspect {
			rowStyles = append(rowStyles,
				[2]string{"background", "rgba(127, 29, 29, 0.35)"},
				[2]string{"border-left", "3px solid #fb7185"},
			)
		}
		setStyles(tr, rowStyles)

		idText := "#" + strconv.FormatUint(lt.OwnerID, 10)
		labelText := lt.Label
		if labelText == "" {
			labelText = "(unnamed)"
		}
		if lt.LeakSuspect {
			labelText = "! " + labelText
		}
		ageText := formatAgeMS(lt.AgeMS)
		cleanupText := strconv.Itoa(lt.CleanupCount)
		if lt.ChildCount > 0 {
			cleanupText += " (" + strconv.Itoa(lt.ChildCount) + "ch)"
		}
		sitesText := "-"
		if len(lt.CleanupLabels) > 0 {
			s := ""
			for i, lbl := range lt.CleanupLabels {
				if i > 0 {
					s += ", "
				}
				s += lbl
			}
			if len(s) > 48 {
				s = s[:45] + "..."
			}
			sitesText = s
		}

		labelColor := "#e2e8f0"
		cleanupColor := "#38bdf8"
		if lt.LeakSuspect {
			labelColor = "#fecaca"
			cleanupColor = "#fb7185"
		}

		appendTableCell(doc, tr, idText, "#94a3b8", true)
		appendTableCell(doc, tr, labelText, labelColor, false)
		appendTableCell(doc, tr, ageText, "#94a3b8", true)
		appendTableCell(doc, tr, cleanupText, cleanupColor, true)
		appendTableCell(doc, tr, sitesText, "#cbd5e1", false)

		tbody.Call("appendChild", tr)
	}
	table.Call("appendChild", tbody)
	tableWrap.Call("appendChild", table)
	content.Call("appendChild", tableWrap)

	if len(lifetimes) > limit {
		note := "Showing top " + strconv.Itoa(limit) + " of " + strconv.Itoa(len(lifetimes)) + " live owners."
		content.Call("appendChild", createEmptyNote(doc, note))
	}
}

func (ov *devOverlay) renderStoresTab(doc, content js.Value, stores []StoreSnapshot) {
	const maxOverlayStoreEntries = 40

	totalMutations := 0
	for _, st := range stores {
		totalMutations += st.Total
	}

	grid := createMetricGrid(doc)
	grid.Call("appendChild", createMetricCard(doc, "Named Stores", strconv.Itoa(len(stores)), "#38bdf8"))
	grid.Call("appendChild", createMetricCard(doc, "Mutations", strconv.Itoa(totalMutations), "#34d399"))
	content.Call("appendChild", grid)

	if len(stores) == 0 {
		content.Call("appendChild", createEmptyNote(doc, "No named stores registered. Call store.SetDebugName(ctx, \"name\")."))
		return
	}

	for _, st := range stores {
		header := doc.Call("createElement", "div")
		setStyles(header, [][2]string{
			{"display", "flex"},
			{"justify-content", "space-between"},
			{"align-items", "center"},
			{"gap", "8px"},
			{"margin-top", "4px"},
		})

		nameEl := createSectionTitle(doc, st.Name)
		metaEl := doc.Call("createElement", "span")
		metaEl.Set("textContent", "#"+strconv.Itoa(st.Current)+" / "+strconv.Itoa(st.Total)+" total")
		setStyles(metaEl, [][2]string{
			{"color", "#64748b"},
			{"font-size", "10px"},
			{"white-space", "nowrap"},
		})
		header.Call("appendChild", nameEl)
		header.Call("appendChild", metaEl)
		content.Call("appendChild", header)

		list := doc.Call("createElement", "div")
		setStyles(list, [][2]string{
			{"display", "flex"},
			{"flex-direction", "column"},
			{"gap", "4px"},
		})

		shown := 0
		for i := len(st.Entries) - 1; i >= 0 && shown < maxOverlayStoreEntries; i-- {
			entry := st.Entries[i]
			shown++

			row := doc.Call("createElement", "div")
			rowStyles := [][2]string{
				{"display", "flex"},
				{"justify-content", "space-between"},
				{"align-items", "center"},
				{"gap", "6px"},
				{"padding", "4px 6px"},
				{"background", "#1e293b"},
				{"border-radius", "6px"},
				{"border", "1px solid transparent"},
			}
			if entry.Current {
				rowStyles = append(rowStyles,
					[2]string{"background", "#0c2d48"},
					[2]string{"border-color", "#0ea5e9"},
				)
			}
			setStyles(row, rowStyles)

			left := doc.Call("createElement", "div")
			setStyles(left, [][2]string{
				{"display", "flex"},
				{"flex-direction", "column"},
				{"min-width", "0"},
				{"flex", "1"},
			})

			topLine := doc.Call("createElement", "span")
			topLine.Set("textContent", "#"+strconv.Itoa(entry.Index)+" "+entry.Action)
			topColor := "#e2e8f0"
			if entry.Current {
				topColor = "#38bdf8"
			}
			setStyles(topLine, [][2]string{
				{"color", topColor},
				{"font-size", "11px"},
				{"font-weight", "600"},
				{"white-space", "nowrap"},
				{"overflow", "hidden"},
				{"text-overflow", "ellipsis"},
			})
			left.Call("appendChild", topLine)

			if entry.Summary != "" {
				sumEl := doc.Call("createElement", "span")
				sumText := entry.Summary
				if len(sumText) > overlayMaxValueLen {
					sumText = sumText[:overlayMaxValueLen-3] + "..."
				}
				sumEl.Set("textContent", sumText)
				setStyles(sumEl, [][2]string{
					{"color", "#94a3b8"},
					{"font-size", "10px"},
					{"word-break", "break-word"},
				})
				left.Call("appendChild", sumEl)
			}

			row.Call("appendChild", left)

			if entry.Current {
				curBadge := doc.Call("createElement", "span")
				curBadge.Set("textContent", "current")
				setStyles(curBadge, [][2]string{
					{"color", "#38bdf8"},
					{"font-size", "10px"},
					{"font-weight", "700"},
					{"white-space", "nowrap"},
				})
				row.Call("appendChild", curBadge)
			} else {
				btn := createOverlayButton(doc, "Jump", "Time-travel store "+st.Name+" to #"+strconv.Itoa(entry.Index))
				btn.Call("setAttribute", "data-fw-store-name", st.Name)
				btn.Call("setAttribute", "data-fw-store-index", strconv.Itoa(entry.Index))
				storeName := st.Name
				entryIdx := entry.Index
				ov.addStoreListener(btn, "click", func(_ js.Value, _ []js.Value) any {
					if TimeTravelStore(storeName, entryIdx) {
						ov.render()
					}
					return nil
				})
				row.Call("appendChild", btn)
			}

			list.Call("appendChild", row)
		}
		content.Call("appendChild", list)

		if len(st.Entries) > maxOverlayStoreEntries {
			note := "Showing latest " + strconv.Itoa(maxOverlayStoreEntries) + " of " + strconv.Itoa(len(st.Entries)) + " retained entries."
			content.Call("appendChild", createEmptyNote(doc, note))
		}
	}
}
