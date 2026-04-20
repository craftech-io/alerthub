package httpapi

import (
	"archive/zip"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"alerthub/internal/store"

	"github.com/jackc/pgx/v5/pgxpool"
)

type alertReportPayload struct {
	RangeDays         int
	GeneratedAt       time.Time
	Since             time.Time
	Until             time.Time
	Location          *time.Location
	Data              store.AlertReportData
	SelectedSheetKeys map[string]struct{}
}

const (
	sheetKeySummary   = "summary"
	sheetKeyTopAlerts = "top-alerts"
	sheetKeyTopDays   = "top-days"
	sheetKeyDurations = "alert-durations"
	sheetKeyHistory   = "alert-history"
)

var validSheetKeys = map[string]struct{}{
	sheetKeySummary:   {},
	sheetKeyTopAlerts: {},
	sheetKeyTopDays:   {},
	sheetKeyDurations: {},
	sheetKeyHistory:   {},
}

const (
	xlsxStyleDefault = iota
	xlsxStyleSummaryHeader
	xlsxStyleSummaryValue
	xlsxStyleSummaryTotalEvents
	xlsxStyleSummaryFiringEvents
	xlsxStyleSummaryResolvedEvents
	xlsxStyleSummaryUniqueAlerts
	xlsxStyleSummaryRepeatedAlerts
	xlsxStyleSummaryAveragePerDay
	xlsxStyleSummaryLabelBordered
	xlsxStyleSummaryValueBordered
	xlsxStyleSummaryTotalEventsBordered
	xlsxStyleSummaryFiringEventsBordered
	xlsxStyleSummaryResolvedEventsBordered
	xlsxStyleSummaryUniqueAlertsBordered
	xlsxStyleSummaryRepeatedAlertsBordered
	xlsxStyleSummaryAveragePerDayBordered
	xlsxStyleTopAlertsHeader
	xlsxStyleTopAlertsText
	xlsxStyleTopAlertsTextAlternate
	xlsxStyleTopAlertsWrap
	xlsxStyleTopAlertsWrapAlternate
	xlsxStyleTopDaysFiring
	xlsxStyleTopDaysFiringAlternate
	xlsxStyleTopDaysResolved
	xlsxStyleTopDaysResolvedAlternate
	xlsxStyleTopDaysTotal
	xlsxStyleTopDaysTotalAlternate
)

func handleAlertReport(w http.ResponseWriter, r *http.Request, db *pgxpool.Pool, timezones *timeZoneStore) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	q := r.URL.Query()

	rawTabKeys := q["tabs"]
	var selectedSheetKeys map[string]struct{}
	if len(rawTabKeys) > 0 {
		selectedSheetKeys = make(map[string]struct{}, len(rawTabKeys))
		var invalidTabs []string
		for _, key := range rawTabKeys {
			normalized := strings.ToLower(strings.TrimSpace(key))
			if normalized == "" {
				continue
			}
			if _, ok := validSheetKeys[normalized]; ok {
				selectedSheetKeys[normalized] = struct{}{}
				continue
			}
			invalidTabs = append(invalidTabs, key)
		}

		if len(invalidTabs) > 0 {
			http.Error(w, fmt.Sprintf("pestañas inválidas: %s", strings.Join(invalidTabs, ", ")), http.StatusBadRequest)
			return
		}

		if len(selectedSheetKeys) == 0 {
			http.Error(w, "debes seleccionar al menos una pestaña válida", http.StatusBadRequest)
			return
		}
	}

	location := time.UTC
	if timezones != nil && timezones.Location() != nil {
		location = timezones.Location()
	}
	now := time.Now().In(location)
	generatedAt := now
	var (
		since          time.Time
		untilExclusive time.Time
		untilDisplay   time.Time
		rangeDays      int
		customEndDate  time.Time
		isCustom       bool
	)

	fromStr := q.Get("from")
	toStr := q.Get("to")
	if fromStr != "" || toStr != "" {
		if fromStr == "" || toStr == "" {
			http.Error(w, "debes proporcionar los parámetros from y to", http.StatusBadRequest)
			return
		}

		fromDate, err := time.ParseInLocation("2006-01-02", fromStr, location)
		if err != nil {
			http.Error(w, "parámetro from inválido, usa el formato YYYY-MM-DD", http.StatusBadRequest)
			return
		}
		toDate, err := time.ParseInLocation("2006-01-02", toStr, location)
		if err != nil {
			http.Error(w, "parámetro to inválido, usa el formato YYYY-MM-DD", http.StatusBadRequest)
			return
		}
		if toDate.Before(fromDate) {
			http.Error(w, "la fecha de inicio debe ser anterior o igual a la fecha de fin", http.StatusBadRequest)
			return
		}

		since = fromDate.UTC()
		untilExclusive = toDate.Add(24 * time.Hour).UTC()
		untilDisplay = untilExclusive.In(location).Add(-time.Nanosecond)
		customEndDate = toDate
		isCustom = true

		rangeDays = int(math.Ceil(untilExclusive.Sub(since).Hours() / 24))
		if rangeDays <= 0 {
			rangeDays = 1
		}
	} else {
		daysStr := q.Get("days")
		if daysStr == "" {
			daysStr = "7"
		}
		days, err := strconv.Atoi(daysStr)
		if err != nil {
			http.Error(w, "parámetro days inválido", http.StatusBadRequest)
			return
		}
		switch days {
		case 7, 14, 30, 90, 180, 365:
		default:
			http.Error(w, "rango soportado: 7, 14, 30, 90, 180 o 365 días", http.StatusBadRequest)
			return
		}

		rangeDays = days
		untilExclusive = now.UTC()
		untilDisplay = now
		since = now.Add(-time.Duration(days) * 24 * time.Hour).UTC()
	}

	if !untilExclusive.After(since) {
		http.Error(w, "el rango seleccionado no es válido", http.StatusBadRequest)
		return
	}

	dailyLimit := rangeDays
	if dailyLimit <= 0 {
		dailyLimit = 15
	}

	const topDurationsLimit = 10
	reportData, err := store.FetchAlertReport(r.Context(), db, since, untilExclusive, 0, topDurationsLimit, dailyLimit, location.String())
	if err != nil {
		log.Printf("report fetch error: %v", err)
		http.Error(w, "error generando el reporte", http.StatusInternalServerError)
		return
	}

	displaySince := since
	if !displaySince.IsZero() {
		displaySince = displaySince.Truncate(time.Second)
	}
	displayUntil := untilDisplay
	if !displayUntil.IsZero() {
		displayUntil = displayUntil.Truncate(time.Second)
	}

	payload := alertReportPayload{
		RangeDays:         rangeDays,
		GeneratedAt:       generatedAt,
		Since:             displaySince.In(location),
		Until:             displayUntil.In(location),
		Location:          location,
		Data:              reportData,
		SelectedSheetKeys: selectedSheetKeys,
	}

	format := "xlsx"
	var filename string
	if isCustom {
		filename = fmt.Sprintf(
			"alert-report-%s-a-%s-%s.%s",
			since.Format("20060102"),
			customEndDate.Format("20060102"),
			payload.GeneratedAt.Format("20060102-150405"),
			format,
		)
	} else {
		filename = fmt.Sprintf("alert-report-%dd-%s.%s", rangeDays, payload.GeneratedAt.Format("20060102-150405"), format)
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Cache-Control", "no-store")

	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	if err := writeAlertReportExcel(w, payload); err != nil {
		log.Printf("excel write error: %v", err)
	}
}

func writeAlertReportExcel(w io.Writer, payload alertReportPayload) error {
	const summarySheetName = "Resumen"
	if payload.Location == nil {
		payload.Location = time.UTC
	}

	resumenRows := [][]string{
		{"Métrica", "Valor"},
		{"Rango (días)", strconv.Itoa(payload.RangeDays)},
		{"Desde", payload.Since.Format(time.RFC3339)},
		{"Hasta", payload.Until.Format(time.RFC3339)},
		{"Generado", payload.GeneratedAt.Format(time.RFC3339)},
		{"Eventos totales", fmt.Sprintf("%d", payload.Data.Summary.TotalEvents)},
		{"Eventos firing", fmt.Sprintf("%d", payload.Data.Summary.FiringEvents)},
		{"Eventos resueltos", fmt.Sprintf("%d", payload.Data.Summary.ResolvedEvents)},
		{"Alertas únicas", fmt.Sprintf("%d", payload.Data.Summary.UniqueAlerts)},
		{"Alertas repetidas", fmt.Sprintf("%d", payload.Data.Summary.RepeatedAlerts)},
	}
	if payload.RangeDays > 0 {
		avgPerDay := float64(payload.Data.Summary.TotalEvents) / float64(payload.RangeDays)
		resumenRows = append(resumenRows, []string{"Promedio por día", fmt.Sprintf("%.1f", avgPerDay)})
	} else {
		resumenRows = append(resumenRows, []string{"Promedio por día", "0.0"})
	}
	if payload.Data.Summary.FirstEvent != nil {
		resumenRows = append(resumenRows, []string{"Primer evento", payload.Data.Summary.FirstEvent.In(payload.Location).Format(time.RFC3339)})
	}
	if payload.Data.Summary.LastEvent != nil {
		resumenRows = append(resumenRows, []string{"Último evento", payload.Data.Summary.LastEvent.In(payload.Location).Format("2006-01-02")})
	}

	trendRows := buildDailyTrendRows(payload)
	summaryCharts := make([]xlsxChart, 0, 3)
	auxiliarySheets := make([]xlsxSheet, 0, 3)

	const (
		summaryChartStartColumn = 3 // columna D (base cero)
		summaryChartStartRow    = 0 // fila 1 (base cero)
		summaryChartWidth       = 15
		summaryChartHeight      = 15
		summaryChartRowSpacing  = 0
	)
	nextChartRow := summaryChartStartRow
	defaultAnchor := func(startRow int) xlsxChartAnchor {
		return xlsxChartAnchor{
			FromCol:    summaryChartStartColumn,
			FromColOff: 0,
			FromRow:    startRow,
			FromRowOff: 0,
			ToCol:      summaryChartStartColumn + summaryChartWidth,
			ToColOff:   0,
			ToRow:      startRow + summaryChartHeight,
			ToRowOff:   0,
		}
	}
	addSummaryChart := func(chart xlsxChart) {
		if chart.Anchor == (xlsxChartAnchor{}) {
			chart.Anchor = defaultAnchor(nextChartRow)
			nextChartRow += summaryChartHeight + summaryChartRowSpacing
		} else {
			summaryCharts = append(summaryCharts, chart)
			nextChartRow = chart.Anchor.ToRow + summaryChartRowSpacing
			return
		}
		summaryCharts = append(summaryCharts, chart)
	}

	if len(trendRows) > 1 {
		const chartDataSheetName = "Resumen - Datos diarios"
		dataEnd := len(trendRows)
		addSummaryChart(xlsxChart{
			Title:                 "Alertas Firing",
			SeriesName:            "Firing por día",
			Type:                  xlsxChartTypeLine,
			CategoryRange:         fmt.Sprintf("'%s'!$A$2:$A$%d", chartDataSheetName, dataEnd),
			ValueRange:            fmt.Sprintf("'%s'!$B$2:$B$%d", chartDataSheetName, dataEnd),
			CategoryAxisTitle:     "Día",
			ValueAxisTitle:        "Alertas por día",
			SeriesFillRGB:         "2563EB",
			PlotAreaFillRGB:       "FFFFFF",
			ChartAreaFillRGB:      "FFFFFF",
			ChartAreaLineRGB:      "000000",
			HideLegend:            true,
			ShowMarkers:           true,
			MarkerSymbol:          "circle",
			MarkerSize:            7,
			ShowValueDataLabels:   true,
			DataLabelPosition:     xlsxDataLabelPositionTop,
			DataLabelNumberFormat: "0",
			SmoothLine:            true,
			ZIndex:                20,
		})
		auxiliarySheets = append(auxiliarySheets, xlsxSheet{
			Name:  chartDataSheetName,
			Table: trendRows,
			State: "hidden",
		})
	}

	sortedTopAlerts := append([]store.AlertReportTopAlert(nil), payload.Data.TopAlerts...)
	sort.Slice(sortedTopAlerts, func(i, j int) bool {
		if sortedTopAlerts[i].FiringEvents == sortedTopAlerts[j].FiringEvents {
			return sortedTopAlerts[i].RuleName < sortedTopAlerts[j].RuleName
		}
		return sortedTopAlerts[i].FiringEvents > sortedTopAlerts[j].FiringEvents
	})

	// Tabla visible para la nueva hoja "Top Alertas": 3 columnas (Alerta, Deployment/Queue/Nodepool, Eventos firing)
	topAlertsCountsRows := [][]string{{"Alerta", "Deployment/Queue/Nodepool", "Eventos firing"}}
	{
		for _, item := range sortedTopAlerts {
			if item.FiringEvents <= 0 {
				continue
			}
			topAlertsCountsRows = append(topAlertsCountsRows, []string{
				item.RuleName,
				item.Context,
				fmt.Sprintf("%d", item.FiringEvents), // entero
			})
		}
		if len(topAlertsCountsRows) == 1 {
			topAlertsCountsRows = append(topAlertsCountsRows, []string{"Sin datos", "", "0"})
		}
	}
	const topAlertsChartDataSheetName = "Resumen - Top alertas"
	topAlertsChartRows := buildTopAlertChartRows(sortedTopAlerts)
	topAlertsChartDataEnd := len(topAlertsChartRows)
	const topAlertsLegendOffset = 14
	legendRows := buildTopAlertsLegendRowsForSheet(topAlertsChartRows, topAlertsLegendOffset)

	if topAlertsChartDataEnd > 1 {
		topAlertsPalette := summaryChartPalette(topAlertsChartDataEnd - 1)
		topAlertsRow := nextChartRow
		addSummaryChart(xlsxChart{
			Title:                "Top 5 alertas",
			SeriesName:           "Top 5 alertas",
			Type:                 xlsxChartTypePie,
			CategoryRange:        fmt.Sprintf("'%s'!$D$2:$D$%d", topAlertsChartDataSheetName, topAlertsChartDataEnd),
			ValueRange:           fmt.Sprintf("'%s'!$B$2:$B$%d", topAlertsChartDataSheetName, topAlertsChartDataEnd),
			ShowPercentLabels:    true,
			ShowValueDataLabels:  false,
			ShowCategoryInLabels: false,
			HideLegend:           false,
			LegendPosition:       "r",
			VaryColors:           true,
			PointFillRGB:         topAlertsPalette,
			ChartAreaFillRGB:     "FFFFFF",
			PlotAreaFillRGB:      "FFFFFF",
			ChartAreaLineRGB:     "000000",
			PlotAreaLineRGB:      "000000",
			ManualLayout: &xlsxManualLayout{
				LayoutTarget: "outer",
				XMode:        "factor", YMode: "factor", WMode: "factor", HMode: "factor",
				X: 0.50, Y: 0.0, W: 0.5, H: 0.01,
			},
			EditAs:         "absolute",
			LockMoveResize: true,
			ZIndex:         50,
			Anchor: xlsxChartAnchor{
				FromCol: 3, FromRow: topAlertsRow,
				ToCol: 18, ToRow: topAlertsRow + summaryChartHeight,
			},
		})

		auxiliarySheets = append(auxiliarySheets, xlsxSheet{
			Name:  topAlertsChartDataSheetName,
			Table: topAlertsChartRows,
			State: "hidden",
		})
	}

	durationChartRows := buildDurationChartRows(payload.Data.TopDurations)
	if len(durationChartRows) > 1 {
		const chartDataSheetName = "Resumen - Duraciones"
		dataEnd := len(durationChartRows)
		palette := summaryChartPalette(dataEnd - 1)
		addSummaryChart(xlsxChart{
			Title:                 "Top 5 promedio de alertas",
			SeriesName:            "Duración promedio (horas)",
			Type:                  xlsxChartTypeColumn,
			BarDirection:          "bar",
			CategoryRange:         fmt.Sprintf("'%s'!$A$2:$A$%d", chartDataSheetName, dataEnd),
			ValueRange:            fmt.Sprintf("'%s'!$B$2:$B$%d", chartDataSheetName, dataEnd),
			CategoryAxisTitle:     "Alerta",
			ValueAxisTitle:        "Duración promedio (horas)",
			PlotAreaFillRGB:       "FFFFFF",
			ChartAreaFillRGB:      "FFFFFF",
			ChartAreaLineRGB:      "000000",
			ShowValueDataLabels:   true,
			DataLabelPosition:     xlsxDataLabelPositionOutsideEnd,
			DataLabelNumberFormat: `0 "hrs"`,
			HideLegend:            true,
			VaryColors:            true,
			PointFillRGB:          palette,
			ReverseCategories:     true,
		})
		auxiliarySheets = append(auxiliarySheets, xlsxSheet{
			Name:  chartDataSheetName,
			Table: durationChartRows,
			State: "hidden",
		})
	}

	topDaysRows := [][]string{{"Fecha", "Eventos firing", "Eventos resueltos", "Eventos totales"}}
	for _, item := range payload.Data.TopDays {
		topDaysRows = append(topDaysRows, []string{
			item.Day.In(payload.Location).Format("2006-01-02"),
			fmt.Sprintf("%d", item.FiringEvents),
			fmt.Sprintf("%d", item.ResolvedEvents),
			fmt.Sprintf("%d", item.TotalEvents),
		})
	}
	if len(topDaysRows) == 1 {
		topDaysRows = append(topDaysRows, []string{"Sin datos", "0", "0", "0"})
	}

	durationRows := [][]string{{"Regla", "Deployment/Queue/Nodepool", "Alertas", "Duración total (hh:mm:ss)"}}
	for _, item := range payload.Data.TopDurations {
		durationRows = append(durationRows, []string{
			item.RuleName,
			item.Context,
			fmt.Sprintf("%d", item.EventCount),
			formatDuration(item.TotalDuration),
		})
	}
	if len(durationRows) == 1 {
		durationRows = append(durationRows, []string{"Sin datos", "", "0", "00:00:00"})
	}

	historyRows := [][]string{{"Recibido", "Regla", "Status", "Queue", "Deployment", "Pod", "Descripción", "Duración (hh:mm:ss)"}}
	for _, item := range payload.Data.Events {
		historyRows = append(historyRows, []string{
			item.ReceivedAt.In(payload.Location).Format(time.RFC3339),
			item.RuleName,
			item.Status,
			item.Queue,
			item.Deployment,
			item.Pod,
			item.Description,
			formatDuration(item.Duration),
		})
	}
	if len(historyRows) == 1 {
		historyRows = append(historyRows, []string{"Sin datos", "", "", "", "", "", "", "00:00:00"})
	}

	type sheetDefinition struct {
		key   string
		sheet xlsxSheet
	}

	summarySheet := xlsxSheet{
		Name:         summarySheetName,
		Table:        resumenRows,
		ColumnWidths: []float64{excelColumnWidthFromChars(28), excelColumnWidthFromChars(32)},
		FreezePane:   &xlsxFreezePane{Row: 2, Column: 1},
		Customize:    applySummaryStyles,
		Charts:       summaryCharts,
	}
	topAlertsOldVisible := xlsxSheet{
		Name:  "Top de alertas",
		Table: legendRows,
		ColumnWidths: func() []float64 {
			widths := make([]float64, 0, topAlertsLegendOffset+2)
			for i := 0; i < topAlertsLegendOffset; i++ {
				widths = append(widths, excelColumnWidthFromChars(2))
			}
			widths = append(widths,
				excelColumnWidthFromChars(42),
				excelColumnWidthFromChars(14),
			)
			return widths
		}(),
		FreezePane: &xlsxFreezePane{Row: 2, Column: topAlertsLegendOffset + 1},
		Customize:  applyTopAlertsStyles,
		State:      "hidden",
	}
	topAlertsVisibleNew := xlsxSheet{
		Name:  "Top Alertas",
		Table: topAlertsCountsRows,
		ColumnWidths: []float64{
			excelColumnWidthFromChars(60), // A ≈ 50 caracteres de ancho
			excelColumnWidthFromChars(50), // B ≈ 40 caracteres
			excelColumnWidthFromChars(20), // B ≈ 40 caracteres,
		},
		FreezePane: &xlsxFreezePane{Row: 2, Column: 1},
		Customize:  applyTopCountsStyles,
	}
	allSheets := []sheetDefinition{
		{key: sheetKeySummary, sheet: summarySheet},
		{key: sheetKeyTopAlerts, sheet: topAlertsVisibleNew},
		{key: sheetKeyTopDays, sheet: xlsxSheet{Name: "Alertas diarias", Table: topDaysRows, ColumnWidths: []float64{2, 2, 2, 2}, Customize: applyTopDaysStyles}},
		{key: sheetKeyDurations, sheet: xlsxSheet{Name: "Duracion de Alertas", Table: durationRows, ColumnWidths: []float64{3, 3, 3, 3}, Customize: applyTableStyles}},
		{key: sheetKeyHistory, sheet: xlsxSheet{Name: "Historial de Alertas", Table: historyRows, ColumnWidths: []float64{2.5, 5, 2, 5, 5, 5, 5, 2.5}, Customize: applyTableStyles}},
	}

	includeAllSheets := len(payload.SelectedSheetKeys) == 0
	sheets := make([]xlsxSheet, 0, len(allSheets)+1)
	summaryIncluded := false
	for _, def := range allSheets {
		if includeAllSheets {
			sheets = append(sheets, def.sheet)
			if def.key == sheetKeySummary {
				summaryIncluded = true
			}
			continue
		}
		if _, ok := payload.SelectedSheetKeys[def.key]; ok {
			sheets = append(sheets, def.sheet)
			if def.key == sheetKeySummary {
				summaryIncluded = true
			}
		}
	}

	if len(sheets) == 0 {
		sheets = append(sheets, allSheets[0].sheet)
		summaryIncluded = true
	}

	// Mantén la hoja original "Top de alertas" oculta pero incluida.
	sheets = append(sheets, topAlertsOldVisible)

	if summaryIncluded && len(auxiliarySheets) > 0 {
		sheets = append(sheets, auxiliarySheets...)
	}

	zw := zip.NewWriter(w)

	var drawingCount, chartCount int
	for _, sheet := range sheets {
		if len(sheet.Charts) > 0 {
			drawingCount++
			chartCount += len(sheet.Charts)
		}
	}

	if err := addZipFile(zw, "[Content_Types].xml", buildContentTypesXML(len(sheets), drawingCount, chartCount)); err != nil {
		_ = zw.Close()
		return err
	}
	if err := addZipFile(zw, "_rels/.rels", rootRelsXML()); err != nil {
		_ = zw.Close()
		return err
	}
	if err := addZipFile(zw, "docProps/app.xml", docPropsAppXML()); err != nil {
		_ = zw.Close()
		return err
	}
	if err := addZipFile(zw, "docProps/core.xml", docPropsCoreXML(payload.GeneratedAt)); err != nil {
		_ = zw.Close()
		return err
	}
	if err := addZipFile(zw, "xl/workbook.xml", buildWorkbookXML(sheets)); err != nil {
		_ = zw.Close()
		return err
	}
	if err := addZipFile(zw, "xl/_rels/workbook.xml.rels", buildWorkbookRelsXML(len(sheets))); err != nil {
		_ = zw.Close()
		return err
	}
	if err := addZipFile(zw, "xl/styles.xml", defaultStylesXML()); err != nil {
		_ = zw.Close()
		return err
	}

	sheetRels := make([]struct {
		index int
		xml   string
	}, 0, drawingCount)
	drawingResources := make([]struct {
		drawingIndex int
		charts       []drawingChartReference
	}, 0, drawingCount)
	chartResources := make([]struct {
		index int
		xml   string
	}, 0, chartCount)
	drawingCounter := 0
	chartCounter := 0

	for i, sheet := range sheets {
		sheetData := tableToSheetData(sheet.Table)
		if sheet.Customize != nil {
			sheet.Customize(&sheetData)
		}
		drawingRID := ""
		if len(sheet.Charts) > 0 {
			drawingCounter++
			drawingRID = "rId1"
			sheetRels = append(sheetRels, struct {
				index int
				xml   string
			}{
				index: i + 1,
				xml:   buildSheetRelsXML(drawingCounter),
			})
			chartRefs := make([]drawingChartReference, 0, len(sheet.Charts))
			for chartIdx, chart := range sheet.Charts {
				chartCounter++
				relID := fmt.Sprintf("rId%d", chartIdx+1)
				chartRefs = append(chartRefs, drawingChartReference{
					Chart:      chart,
					RelID:      relID,
					ChartIndex: chartCounter,
				})
				chartResources = append(chartResources, struct {
					index int
					xml   string
				}{
					index: chartCounter,
					xml:   buildChartXML(chart),
				})
			}
			drawingResources = append(drawingResources, struct {
				drawingIndex int
				charts       []drawingChartReference
			}{
				drawingIndex: drawingCounter,
				charts:       chartRefs,
			})
		}
		xml := buildSheetXML(sheetData, sheet.ColumnWidths, sheet.FreezePane, drawingRID)
		path := fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1)
		if err := addZipFile(zw, path, xml); err != nil {
			_ = zw.Close()
			return err
		}
	}

	for _, rel := range sheetRels {
		path := fmt.Sprintf("xl/worksheets/_rels/sheet%d.xml.rels", rel.index)
		if err := addZipFile(zw, path, rel.xml); err != nil {
			_ = zw.Close()
			return err
		}
	}

	for _, resource := range drawingResources {
		drawingPath := fmt.Sprintf("xl/drawings/drawing%d.xml", resource.drawingIndex)
		drawingXML := buildDrawingXML(resource.charts)
		if err := addZipFile(zw, drawingPath, drawingXML); err != nil {
			_ = zw.Close()
			return err
		}
		drawingRelsPath := fmt.Sprintf("xl/drawings/_rels/drawing%d.xml.rels", resource.drawingIndex)
		drawingRelsXML := buildDrawingRelsXML(resource.charts)
		if err := addZipFile(zw, drawingRelsPath, drawingRelsXML); err != nil {
			_ = zw.Close()
			return err
		}
	}
	for _, resource := range chartResources {
		chartPath := fmt.Sprintf("xl/charts/chart%d.xml", resource.index)
		if err := addZipFile(zw, chartPath, resource.xml); err != nil {
			_ = zw.Close()
			return err
		}
	}

	return zw.Close()
}

func buildDailyTrendRows(payload alertReportPayload) [][]string {
	if payload.RangeDays <= 0 {
		return nil
	}
	location := payload.Location
	if location == nil {
		location = time.UTC
	}

	endReference := payload.Until
	if endReference.IsZero() {
		endReference = payload.GeneratedAt
	}
	if endReference.IsZero() {
		endReference = time.Now().UTC()
	}
	endReference = endReference.In(location)
	endDay := time.Date(endReference.Year(), endReference.Month(), endReference.Day(), 0, 0, 0, 0, location)
	startDay := endDay.AddDate(0, 0, -(payload.RangeDays - 1))

	counts := make(map[time.Time]int64, len(payload.Data.TopDays))
	for _, item := range payload.Data.TopDays {
		day := item.Day.In(location)
		day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, location)
		counts[day] = item.FiringEvents
	}

	rows := make([][]string, 0, payload.RangeDays+1)
	rows = append(rows, []string{"Fecha", "Alertas firing"})
	for current := startDay; !current.After(endDay); current = current.AddDate(0, 0, 1) {
		count := counts[current]
		rows = append(rows, []string{
			current.Format("02/01"),
			strconv.FormatInt(count, 10),
		})
	}

	return rows
}

func buildTopAlertChartRows(items []store.AlertReportTopAlert) [][]string {
	rows := [][]string{{"Alerta", "Eventos firing", "Porcentaje", "Etiqueta"}}
	filtered := make([]store.AlertReportTopAlert, 0, len(items))
	var totalEvents int64
	for _, item := range items {
		if item.FiringEvents <= 0 {
			continue
		}
		filtered = append(filtered, item)
		totalEvents += item.FiringEvents
	}
	if totalEvents <= 0 {
		return rows
	}

	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].FiringEvents == filtered[j].FiringEvents {
			return filtered[i].RuleName < filtered[j].RuleName
		}
		return filtered[i].FiringEvents > filtered[j].FiringEvents
	})
	const limit = 5
	var totalIncluded int64
	for i := 0; i < len(filtered) && i < limit; i++ {
		totalIncluded += filtered[i].FiringEvents
	}
	if totalIncluded <= 0 {
		return rows
	}
	for i := 0; i < len(filtered) && i < limit; i++ {
		item := filtered[i]
		percent := (float64(item.FiringEvents) / float64(totalIncluded)) * 100
		pInt := int(math.Round(percent)) // entero

		label := fmt.Sprintf("%s (%d%%)", item.RuleName, pInt)
		rows = append(rows, []string{
			item.RuleName,
			fmt.Sprintf("%d", item.FiringEvents),
			fmt.Sprintf("%d", pInt), // “Porcentaje” entero
			label,
		})
	}
	return rows
}

func buildTopAlertsLegendRowsForSheet(src [][]string, leftOffsetCols int) [][]string {
	out := make([][]string, 0, len(src))
	header := make([]string, leftOffsetCols)
	header = append(header, "Alerta", "% de eventos")
	out = append(out, header)

	if len(src) <= 1 {
		row := make([]string, leftOffsetCols)
		row = append(row, "Sin datos", "0%")
		out = append(out, row)
		return out
	}

	for i := 1; i < len(src); i++ {
		name := src[i][0]
		pct := strings.TrimSpace(src[i][2]) // entero como string
		if !strings.HasSuffix(pct, "%") {
			pct += "%"
		}

		row := make([]string, leftOffsetCols)
		row = append(row, name, pct)
		out = append(out, row)
	}
	return out
}

func buildDurationChartRows(items []store.AlertReportDuration) [][]string {
	rows := [][]string{{"Alerta", "Duración promedio (horas)"}}
	filtered := make([]store.AlertReportDuration, 0, len(items))
	for _, item := range items {
		if item.AvgDuration <= 0 {
			continue
		}
		filtered = append(filtered, item)
	}
	if len(filtered) == 0 {
		return rows
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].AvgDuration == filtered[j].AvgDuration {
			return filtered[i].RuleName < filtered[j].RuleName
		}
		return filtered[i].AvgDuration > filtered[j].AvgDuration
	})
	const limit = 5
	var othersWeighted float64
	var othersCount float64
	for idx, item := range filtered {
		hours := item.AvgDuration.Hours()
		if hours < 0 {
			hours = 0
		}
		if idx < limit {
			rows = append(rows, []string{
				item.RuleName,
				fmt.Sprintf("%.2f", hours),
			})
			continue
		}
		if item.EventCount <= 0 {
			continue
		}
		othersWeighted += hours * float64(item.EventCount)
		othersCount += float64(item.EventCount)
	}
	if othersCount > 0 {
		avgHours := othersWeighted / othersCount
		rows = append(rows, []string{
			"Varias",
			fmt.Sprintf("%.2f", avgHours),
		})
	}
	return rows
}

func summaryChartPalette(count int) []string {
	if count <= 0 {
		return nil
	}
	base := []string{
		"2563EB", "16A34A", "DC2626", "EA580C", "9333EA", "0EA5E9", "14B8A6", "E11D48", "A16207", "4C1D95",
		"0369A1", "D946EF", "059669", "F97316", "0F172A", "22D3EE",
	}
	palette := make([]string, 0, count)
	for len(palette) < count {
		palette = append(palette, base[len(palette)%len(base)])
	}
	return palette
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	seconds := int64(d.Round(time.Second) / time.Second)
	if seconds < 0 {
		seconds = 0
	}
	hours := seconds / 3600
	minutes := (seconds % 3600) / 60
	secs := seconds % 60
	return fmt.Sprintf("%02d:%02d:%02d", hours, minutes, secs)
}

type xlsxCell struct {
	Value   string
	Numeric bool
	Style   int
}

type xlsxConditionalFormat struct {
	Sqref    string
	Colors   [3]string
	MidType  string
	MidValue string
}

type xlsxSheetData struct {
	Rows               [][]xlsxCell
	ConditionalFormats []xlsxConditionalFormat
}

func addZipFile(zw *zip.Writer, name, content string) error {
	f, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, content)
	return err
}

func buildContentTypesXML(sheetCount, drawingCount, chartCount int) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">`)
	b.WriteString(`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>`)
	b.WriteString(`<Default Extension="xml" ContentType="application/xml"/>`)
	b.WriteString(`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`)
	b.WriteString(`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>`)
	b.WriteString(`<Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>`)
	b.WriteString(`<Override PartName="/docProps/app.xml" ContentType="application/vnd.openxmlformats-officedocument.extended-properties+xml"/>`)
	for i := 1; i <= sheetCount; i++ {
		fmt.Fprintf(&b, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, i)
	}
	for i := 1; i <= drawingCount; i++ {
		fmt.Fprintf(&b, `<Override PartName="/xl/drawings/drawing%d.xml" ContentType="application/vnd.openxmlformats-officedocument.drawing+xml"/>`, i)
	}
	for i := 1; i <= chartCount; i++ {
		fmt.Fprintf(&b, `<Override PartName="/xl/charts/chart%d.xml" ContentType="application/vnd.openxmlformats-officedocument.drawingml.chart+xml"/>`, i)
	}
	b.WriteString(`</Types>`)
	return b.String()
}

func rootRelsXML() string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/><Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties" Target="docProps/app.xml"/></Relationships>`
}

func docPropsAppXML() string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties" xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes"><Application>Alerthub</Application></Properties>`
}

func docPropsCoreXML(ts time.Time) string {
	iso := ts.UTC().Format(time.RFC3339)
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:dcmitype="http://purl.org/dc/dcmitype/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><dc:creator>Alerthub</dc:creator><cp:lastModifiedBy>Alerthub</cp:lastModifiedBy><dcterms:created xsi:type="dcterms:W3CDTF">%s</dcterms:created><dcterms:modified xsi:type="dcterms:W3CDTF">%s</dcterms:modified></cp:coreProperties>`, iso, iso)
}

func buildWorkbookXML(sheets []xlsxSheet) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>`)
	for i, sheet := range sheets {
		stateAttr := ""
		if strings.TrimSpace(sheet.State) != "" {
			stateAttr = fmt.Sprintf(" state=\"%s\"", escapeXML(sheet.State))
		}
		fmt.Fprintf(&b, `<sheet name="%s" sheetId="%d" r:id="rId%d"%s/>`, escapeXML(sheet.Name), i+1, i+1, stateAttr)
	}
	b.WriteString(`</sheets></workbook>`)
	return b.String()
}

func buildWorkbookRelsXML(sheetCount int) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i := 1; i <= sheetCount; i++ {
		fmt.Fprintf(&b, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, i, i)
	}
	fmt.Fprintf(&b, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`, sheetCount+1)
	b.WriteString(`</Relationships>`)
	return b.String()
}

func defaultStylesXML() string {
	fonts := []string{
		`<font><sz val="11"/><color theme="1"/><name val="Calibri"/><family val="2"/></font>`,
		`<font><b/><sz val="11"/><color theme="1"/><name val="Calibri"/><family val="2"/></font>`,
		`<font><b/><sz val="12"/><color theme="1"/><name val="Calibri"/><family val="2"/></font>`,
		`<font><b/><sz val="12"/><color rgb="FF2563EB"/><name val="Calibri"/><family val="2"/></font>`,
		`<font><b/><sz val="12"/><color rgb="FFB91C1C"/><name val="Calibri"/><family val="2"/></font>`,
		`<font><b/><sz val="12"/><color rgb="FF166534"/><name val="Calibri"/><family val="2"/></font>`,
		`<font><b/><sz val="12"/><color rgb="FF7C3AED"/><name val="Calibri"/><family val="2"/></font>`,
		`<font><b/><sz val="12"/><color rgb="FFB45309"/><name val="Calibri"/><family val="2"/></font>`,
		`<font><b/><sz val="12"/><color rgb="FF0F766E"/><name val="Calibri"/><family val="2"/></font>`,
		`<font><sz val="12"/><color rgb="FF111827"/><name val="Segoe UI"/><family val="2"/></font>`,
		`<font><b/><sz val="12"/><color rgb="FF111827"/><name val="Segoe UI"/><family val="2"/></font>`,
		`<font><sz val="12"/><color rgb="FFB91C1C"/><name val="Segoe UI"/><family val="2"/></font>`,
		`<font><sz val="12"/><color rgb="FF92400E"/><name val="Segoe UI"/><family val="2"/></font>`,
		`<font><sz val="12"/><color rgb="FF334155"/><name val="Segoe UI"/><family val="2"/></font>`,
		`<font><sz val="12"/><color rgb="FF15803D"/><name val="Segoe UI"/><family val="2"/></font>`,
		`<font><sz val="12"/><color rgb="FF1D4ED8"/><name val="Segoe UI"/><family val="2"/></font>`,
	}

	fills := []string{
		`<fill><patternFill patternType="none"/></fill>`,
		`<fill><patternFill patternType="gray125"/></fill>`,
		`<fill><patternFill patternType="solid"><fgColor rgb="FFF1F5F9"/><bgColor indexed="64"/></patternFill></fill>`,
		`<fill><patternFill patternType="solid"><fgColor rgb="FFEEF2FF"/><bgColor indexed="64"/></patternFill></fill>`,
		`<fill><patternFill patternType="solid"><fgColor rgb="FFFEE2E2"/><bgColor indexed="64"/></patternFill></fill>`,
		`<fill><patternFill patternType="solid"><fgColor rgb="FFDCFCE7"/><bgColor indexed="64"/></patternFill></fill>`,
		`<fill><patternFill patternType="solid"><fgColor rgb="FFF5F3FF"/><bgColor indexed="64"/></patternFill></fill>`,
		`<fill><patternFill patternType="solid"><fgColor rgb="FFFEF3C7"/><bgColor indexed="64"/></patternFill></fill>`,
		`<fill><patternFill patternType="solid"><fgColor rgb="FFCCFBF1"/><bgColor indexed="64"/></patternFill></fill>`,
		`<fill><patternFill patternType="solid"><fgColor rgb="FFE5E7EB"/><bgColor indexed="64"/></patternFill></fill>`,
		`<fill><patternFill patternType="solid"><fgColor rgb="FFE2E8F0"/><bgColor indexed="64"/></patternFill></fill>`,
	}

	cellXfs := []string{
		`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>`,
		`<xf numFmtId="0" fontId="1" fillId="2" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1"/>`,
		`<xf numFmtId="0" fontId="2" fillId="0" borderId="0" xfId="0" applyFont="1"/>`,
		`<xf numFmtId="0" fontId="3" fillId="3" borderId="0" xfId="0" applyFont="1" applyFill="1"/>`,
		`<xf numFmtId="0" fontId="4" fillId="4" borderId="0" xfId="0" applyFont="1" applyFill="1"/>`,
		`<xf numFmtId="0" fontId="5" fillId="5" borderId="0" xfId="0" applyFont="1" applyFill="1"/>`,
		`<xf numFmtId="0" fontId="6" fillId="6" borderId="0" xfId="0" applyFont="1" applyFill="1"/>`,
		`<xf numFmtId="0" fontId="7" fillId="7" borderId="0" xfId="0" applyFont="1" applyFill="1"/>`,
		`<xf numFmtId="0" fontId="8" fillId="8" borderId="0" xfId="0" applyFont="1" applyFill="1"/>`,
		`<xf numFmtId="0" fontId="0" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1"/>`,
		`<xf numFmtId="0" fontId="2" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1"/>`,
		`<xf numFmtId="0" fontId="3" fillId="3" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1"/>`,
		`<xf numFmtId="0" fontId="4" fillId="4" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1"/>`,
		`<xf numFmtId="0" fontId="5" fillId="5" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1"/>`,
		`<xf numFmtId="0" fontId="6" fillId="6" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1"/>`,
		`<xf numFmtId="0" fontId="7" fillId="7" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1"/>`,
		`<xf numFmtId="0" fontId="8" fillId="8" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1"/>`,
		`<xf numFmtId="0" fontId="10" fillId="9" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment horizontal="left" vertical="center"/></xf>`,
		`<xf numFmtId="0" fontId="9" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1" applyAlignment="1"><alignment vertical="center"/></xf>`,
		`<xf numFmtId="0" fontId="9" fillId="9" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment vertical="center"/></xf>`,
		`<xf numFmtId="0" fontId="9" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1" applyAlignment="1"><alignment vertical="top" wrapText="1"/></xf>`,
		`<xf numFmtId="0" fontId="9" fillId="9" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment vertical="top" wrapText="1"/></xf>`,
		`<xf numFmtId="0" fontId="11" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1" applyAlignment="1"><alignment vertical="center"/></xf>`,
		`<xf numFmtId="0" fontId="11" fillId="9" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment vertical="center"/></xf>`,
		`<xf numFmtId="0" fontId="14" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1" applyAlignment="1"><alignment vertical="center"/></xf>`,
		`<xf numFmtId="0" fontId="14" fillId="9" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment vertical="center"/></xf>`,
		`<xf numFmtId="0" fontId="15" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1" applyAlignment="1"><alignment vertical="center"/></xf>`,
		`<xf numFmtId="0" fontId="15" fillId="9" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment vertical="center"/></xf>`,
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	fmt.Fprintf(&b, `<fonts count="%d">`, len(fonts))
	for _, font := range fonts {
		b.WriteString(font)
	}
	b.WriteString(`</fonts>`)

	fmt.Fprintf(&b, `<fills count="%d">`, len(fills))
	for _, fill := range fills {
		b.WriteString(fill)
	}
	b.WriteString(`</fills>`)

	b.WriteString(`<borders count="2"><border><left/><right/><top/><bottom/><diagonal/></border><border><left style="thin"><color auto="1"/></left><right style="thin"><color auto="1"/></right><top style="thin"><color auto="1"/></top><bottom style="thin"><color auto="1"/></bottom><diagonal/></border></borders>`)
	b.WriteString(`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>`)

	fmt.Fprintf(&b, `<cellXfs count="%d">`, len(cellXfs))
	for _, xf := range cellXfs {
		b.WriteString(xf)
	}
	b.WriteString(`</cellXfs>`)
	b.WriteString(`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`)

	return b.String()
}

func tableToSheetData(table [][]string) xlsxSheetData {
	rows := make([][]xlsxCell, len(table))
	for i, row := range table {
		cellRow := make([]xlsxCell, len(row))
		for j, value := range row {
			cell := xlsxCell{Value: value, Style: -1}
			if i > 0 && isNumeric(value) {
				cell.Numeric = true
			}
			cellRow[j] = cell
		}
		rows[i] = cellRow
	}
	return xlsxSheetData{Rows: rows}
}

func applySummaryStyles(data *xlsxSheetData) {
	rows := data.Rows
	if len(rows) == 0 {
		return
	}
	for i := range rows[0] {
		rows[0][i].Style = xlsxStyleSummaryHeader
	}
	const summaryBorderLimit = 13
	for i := 1; i < len(rows); i++ {
		if len(rows[i]) == 0 {
			continue
		}
		rowNumber := i + 1
		if rowNumber <= summaryBorderLimit {
			rows[i][0].Style = xlsxStyleSummaryLabelBordered
		} else {
			rows[i][0].Style = xlsxStyleDefault
		}
		if len(rows[i]) > 1 {
			style := xlsxStyleSummaryValue
			switch rows[i][0].Value {
			case "Eventos totales":
				style = xlsxStyleSummaryTotalEvents
			case "Eventos firing":
				style = xlsxStyleSummaryFiringEvents
			case "Eventos resueltos":
				style = xlsxStyleSummaryResolvedEvents
			case "Alertas únicas":
				style = xlsxStyleSummaryUniqueAlerts
			case "Alertas repetidas":
				style = xlsxStyleSummaryRepeatedAlerts
			case "Promedio por día":
				style = xlsxStyleSummaryAveragePerDay
			}
			if rowNumber <= summaryBorderLimit {
				style = borderedSummaryValueStyle(style)
			}
			rows[i][1].Style = style
		}
	}
}

func borderedSummaryValueStyle(style int) int {
	switch style {
	case xlsxStyleSummaryValue:
		return xlsxStyleSummaryValueBordered
	case xlsxStyleSummaryTotalEvents:
		return xlsxStyleSummaryTotalEventsBordered
	case xlsxStyleSummaryFiringEvents:
		return xlsxStyleSummaryFiringEventsBordered
	case xlsxStyleSummaryResolvedEvents:
		return xlsxStyleSummaryResolvedEventsBordered
	case xlsxStyleSummaryUniqueAlerts:
		return xlsxStyleSummaryUniqueAlertsBordered
	case xlsxStyleSummaryRepeatedAlerts:
		return xlsxStyleSummaryRepeatedAlertsBordered
	case xlsxStyleSummaryAveragePerDay:
		return xlsxStyleSummaryAveragePerDayBordered
	default:
		return style
	}
}

func applyTopAlertsStyles(data *xlsxSheetData) {
	rows := data.Rows
	if len(rows) == 0 {
		return
	}

	var dataColumns []int
	for idx := range rows[0] {
		if strings.TrimSpace(rows[0][idx].Value) != "" {
			rows[0][idx].Style = xlsxStyleTopAlertsHeader
			dataColumns = append(dataColumns, idx)
		}
	}

	if len(rows) <= 1 {
		return
	}

	nameIdx, percentIdx := -1, -1
	if len(dataColumns) > 0 {
		nameIdx = dataColumns[0]
	}
	if len(dataColumns) > 1 {
		percentIdx = dataColumns[1]
	}

	for i := 1; i < len(rows); i++ {
		row := rows[i]
		if len(row) == 0 {
			continue
		}

		zebra := i%2 == 0
		textStyle := xlsxStyleTopAlertsText
		if zebra {
			textStyle = xlsxStyleTopAlertsTextAlternate
		}

		if nameIdx >= 0 && nameIdx < len(row) {
			row[nameIdx].Style = textStyle
		}
		if percentIdx >= 0 && percentIdx < len(row) {
			row[percentIdx].Style = textStyle
		}
	}

	lastRow := len(rows)
	if lastRow <= 1 || percentIdx < 0 {
		return
	}

	percentCol := columnName(percentIdx + 1)
	data.ConditionalFormats = append(data.ConditionalFormats,
		xlsxConditionalFormat{
			Sqref:    fmt.Sprintf("%s2:%s%d", percentCol, percentCol, lastRow),
			Colors:   [3]string{"FFF3F4F6", "FFFBBF24", "FFDC2626"},
			MidType:  "percentile",
			MidValue: "50",
		},
	)
}

func applyTopCountsStyles(data *xlsxSheetData) {
	rows := data.Rows
	if len(rows) == 0 {
		return
	}
	// Encabezados
	for i := range rows[0] {
		rows[0][i].Style = xlsxStyleTopAlertsHeader
	}
	if len(rows) <= 1 {
		return
	}
	// Zebra + tipografía
	for i := 1; i < len(rows); i++ {
		row := rows[i]
		style := xlsxStyleTopAlertsText
		if i%2 == 0 {
			style = xlsxStyleTopAlertsTextAlternate
		}
		for j := range row {
			row[j].Style = style
		}
	}
	// Heatmap sobre C
	last := len(rows)
	if last > 1 {
		data.ConditionalFormats = append(data.ConditionalFormats,
			xlsxConditionalFormat{
				Sqref:    fmt.Sprintf("C2:C%d", last),
				Colors:   [3]string{"FFF3F4F6", "FFFBBF24", "FFDC2626"},
				MidType:  "percentile",
				MidValue: "50",
			},
		)
	}
}

func applyTableStyles(data *xlsxSheetData) {
	rows := data.Rows
	if len(rows) == 0 {
		return
	}

	for i := range rows[0] {
		rows[0][i].Style = xlsxStyleTopAlertsHeader
	}

	if len(rows) <= 1 {
		return
	}

	for i := 1; i < len(rows); i++ {
		row := rows[i]
		if len(row) == 0 {
			continue
		}

		textStyle := xlsxStyleTopAlertsText
		if i%2 == 0 {
			textStyle = xlsxStyleTopAlertsTextAlternate
		}

		for j := range row {
			row[j].Style = textStyle
		}
	}
}

func applyTopDaysStyles(data *xlsxSheetData) {
	applyTableStyles(data)

	rows := data.Rows
	if len(rows) <= 1 {
		return
	}

	for i := 1; i < len(rows); i++ {
		row := rows[i]
		if len(row) < 4 {
			continue
		}

		firingStyle := xlsxStyleTopDaysFiring
		resolvedStyle := xlsxStyleTopDaysResolved
		totalStyle := xlsxStyleTopDaysTotal
		if i%2 == 0 {
			firingStyle = xlsxStyleTopDaysFiringAlternate
			resolvedStyle = xlsxStyleTopDaysResolvedAlternate
			totalStyle = xlsxStyleTopDaysTotalAlternate
		}

		row[1].Style = firingStyle
		row[2].Style = resolvedStyle
		row[3].Style = totalStyle
	}
}

func buildSheetXML(data xlsxSheetData, colWidths []float64, freeze *xlsxFreezePane, drawingRID string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`)
	if freeze != nil && (freeze.Row > 1 || freeze.Column > 1) {
		col := freeze.Column
		if col <= 0 {
			col = 1
		}
		row := freeze.Row
		if row <= 0 {
			row = 1
		}
		topLeftCell := fmt.Sprintf("%s%d", columnName(col), row)
		b.WriteString(`<sheetViews><sheetView workbookViewId="0">`)
		b.WriteString(`<pane`)
		if freeze.Column > 1 {
			fmt.Fprintf(&b, ` xSplit="%d"`, freeze.Column-1)
		}
		if freeze.Row > 1 {
			fmt.Fprintf(&b, ` ySplit="%d"`, freeze.Row-1)
		}
		fmt.Fprintf(&b, ` topLeftCell="%s"`, topLeftCell)
		activePane := "topLeft"
		switch {
		case freeze.Row > 1 && freeze.Column > 1:
			activePane = "bottomRight"
		case freeze.Row > 1:
			activePane = "bottomLeft"
		case freeze.Column > 1:
			activePane = "topRight"
		}
		fmt.Fprintf(&b, ` activePane="%s" state="frozen"/>`, activePane)
		b.WriteString(`</sheetView></sheetViews>`)
	}
	if len(colWidths) > 0 {
		b.WriteString(`<cols>`)
		for idx, widthInches := range colWidths {
			if widthInches <= 0 {
				continue
			}
			width := excelColumnWidthFromInches(widthInches)
			if width <= 0 {
				continue
			}
			colIdx := idx + 1
			fmt.Fprintf(&b, `<col min="%d" max="%d" width="%.2f" customWidth="1"/>`, colIdx, colIdx, width)
		}
		b.WriteString(`</cols>`)
	}
	b.WriteString(`<sheetData>`)
	for i, row := range data.Rows {
		if len(row) == 0 {
			continue
		}
		rowIndex := i + 1
		fmt.Fprintf(&b, `<row r="%d">`, rowIndex)
		for j, cell := range row {
			col := columnName(j + 1)
			ref := fmt.Sprintf("%s%d", col, rowIndex)
			styleAttr := ""
			if cell.Style >= 0 {
				styleAttr = fmt.Sprintf(` s="%d"`, cell.Style)
			}
			if cell.Numeric {
				fmt.Fprintf(&b, `<c r="%s"%s><v>%s</v></c>`, ref, styleAttr, escapeXML(cell.Value))
			} else {
				fmt.Fprintf(&b, `<c r="%s"%s t="inlineStr"><is><t>%s</t></is></c>`, ref, styleAttr, escapeXML(cell.Value))
			}
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData>`)

	if len(data.ConditionalFormats) > 0 {
		for idx, cf := range data.ConditionalFormats {
			if cf.Sqref == "" {
				continue
			}
			colors := cf.Colors
			if colors[0] == "" || colors[1] == "" || colors[2] == "" {
				continue
			}
			midType := cf.MidType
			if midType == "" {
				midType = "percentile"
			}
			midValue := cf.MidValue
			if midValue == "" {
				midValue = "50"
			}
			fmt.Fprintf(&b, `<conditionalFormatting sqref="%s">`, escapeXML(cf.Sqref))
			fmt.Fprintf(&b, `<cfRule type="colorScale" priority="%d">`, idx+1)
			b.WriteString(`<colorScale>`)
			b.WriteString(`<cfvo type="min"/>`)
			fmt.Fprintf(&b, `<cfvo type="%s" val="%s"/>`, escapeXML(midType), escapeXML(midValue))
			b.WriteString(`<cfvo type="max"/>`)
			fmt.Fprintf(&b, `<color rgb="%s"/>`, escapeXML(colors[0]))
			fmt.Fprintf(&b, `<color rgb="%s"/>`, escapeXML(colors[1]))
			fmt.Fprintf(&b, `<color rgb="%s"/>`, escapeXML(colors[2]))
			b.WriteString(`</colorScale></cfRule></conditionalFormatting>`)
		}
	}

	if drawingRID != "" {
		fmt.Fprintf(&b, `<drawing r:id="%s"/>`, escapeXML(drawingRID))
	}

	b.WriteString(`</worksheet>`)
	return b.String()
}

func buildSheetRelsXML(drawingIndex int) string {
	if drawingIndex <= 0 {
		drawingIndex = 1
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing%d.xml"/></Relationships>`, drawingIndex)
}

func buildDrawingXML(charts []drawingChartReference) string {
	sort.SliceStable(charts, func(i, j int) bool {
		return charts[i].Chart.ZIndex < charts[j].Chart.ZIndex
	})

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`)
	for idx, ref := range charts {
		chart := ref.Chart
		a := chart.Anchor
		if a.ToCol <= a.FromCol {
			a.ToCol = a.FromCol + 6
		}
		if a.ToRow <= a.FromRow {
			a.ToRow = a.FromRow + 10
		}

		title := strings.TrimSpace(chart.Title)
		if title == "" {
			title = "Gráfico"
		}

		relID := ref.RelID
		if strings.TrimSpace(relID) == "" {
			relID = fmt.Sprintf("rId%d", idx+1)
		}

		mode := strings.TrimSpace(chart.EditAs)
		if mode == "" {
			mode = "absolute"
		}
		fmt.Fprintf(&b, `<xdr:twoCellAnchor editAs="%s">`, escapeXML(mode))

		fmt.Fprintf(&b, `<xdr:from><xdr:col>%d</xdr:col><xdr:colOff>%d</xdr:colOff><xdr:row>%d</xdr:row><xdr:rowOff>%d</xdr:rowOff></xdr:from>`, a.FromCol, a.FromColOff, a.FromRow, a.FromRowOff)
		fmt.Fprintf(&b, `<xdr:to><xdr:col>%d</xdr:col><xdr:colOff>%d</xdr:colOff><xdr:row>%d</xdr:row><xdr:rowOff>%d</xdr:rowOff></xdr:to>`, a.ToCol, a.ToColOff, a.ToRow, a.ToRowOff)

		b.WriteString(`<xdr:graphicFrame macro="">`)
		b.WriteString(`<xdr:nvGraphicFramePr>`)
		fmt.Fprintf(&b, `<xdr:cNvPr id="%d" name="%s"/>`, idx+2, escapeXML(title))
		if chart.LockMoveResize {
			b.WriteString(`<xdr:cNvGraphicFramePr><a:graphicFrameLocks noGrp="1" noMove="1" noResize="1"/></xdr:cNvGraphicFramePr>`)
		} else {
			b.WriteString(`<xdr:cNvGraphicFramePr><a:graphicFrameLocks noGrp="1"/></xdr:cNvGraphicFramePr>`)
		}
		b.WriteString(`</xdr:nvGraphicFramePr>`)
		b.WriteString(`<xdr:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/></xdr:xfrm>`)
		b.WriteString(`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart">`)
		fmt.Fprintf(&b, `<c:chart xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" r:id="%s"/>`, escapeXML(relID))
		b.WriteString(`</a:graphicData></a:graphic>`)
		b.WriteString(`</xdr:graphicFrame><xdr:clientData/>`)
		b.WriteString(`</xdr:twoCellAnchor>`)
	}
	b.WriteString(`</xdr:wsDr>`)
	return b.String()
}

func buildDrawingRelsXML(charts []drawingChartReference) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for idx, ref := range charts {
		relID := strings.TrimSpace(ref.RelID)
		if relID == "" {
			relID = fmt.Sprintf("rId%d", idx+1)
		}
		chartIndex := ref.ChartIndex
		if chartIndex <= 0 {
			chartIndex = 1
		}
		fmt.Fprintf(&b, `<Relationship Id="%s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chart" Target="../charts/chart%d.xml"/>`, escapeXML(relID), chartIndex)
	}
	b.WriteString(`</Relationships>`)
	return b.String()
}

func manualLayoutXML(l *xlsxManualLayout) string {
	if l == nil {
		return ""
	}
	layoutTarget := l.LayoutTarget
	if layoutTarget == "" {
		layoutTarget = "outer"
	}
	xMode := l.XMode
	if xMode == "" {
		xMode = "factor"
	}
	yMode := l.YMode
	if yMode == "" {
		yMode = "factor"
	}
	wMode := l.WMode
	if wMode == "" {
		wMode = "factor"
	}
	hMode := l.HMode
	if hMode == "" {
		hMode = "factor"
	}
	sb := &strings.Builder{}
	sb.WriteString(`<c:layout><c:manualLayout>`)
	fmt.Fprintf(sb, `<c:layoutTarget val="%s"/>`, escapeXML(layoutTarget))
	fmt.Fprintf(sb, `<c:xMode val="%s"/><c:yMode val="%s"/>`, escapeXML(xMode), escapeXML(yMode))
	fmt.Fprintf(sb, `<c:wMode val="%s"/><c:hMode val="%s"/>`, escapeXML(wMode), escapeXML(hMode))
	fmt.Fprintf(sb, `<c:x val="%.2f"/><c:y val="%.2f"/>`, l.X, l.Y)
	fmt.Fprintf(sb, `<c:w val="%.2f"/><c:h val="%.2f"/>`, l.W, l.H)
	sb.WriteString(`</c:manualLayout></c:layout>`)
	return sb.String()
}

func buildChartXML(chart xlsxChart) string {
	chartType := chart.Type
	switch chartType {
	case xlsxChartTypeColumn, xlsxChartTypeLine, xlsxChartTypePie:
	default:
		chartType = xlsxChartTypeLine
	}

	title := strings.TrimSpace(chart.Title)
	seriesName := strings.TrimSpace(chart.SeriesName)
	if seriesName == "" {
		seriesName = "Serie"
	}
	if title == "" {
		title = seriesName
	}
	categoryRange := chart.CategoryRange
	valueRange := chart.ValueRange
	if strings.TrimSpace(categoryRange) == "" {
		categoryRange = "'Sheet1'!$A$1"
	}
	if strings.TrimSpace(valueRange) == "" {
		valueRange = "'Sheet1'!$B$1"
	}

	sanitizeRGB := func(value string) string {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			return ""
		}
		if strings.HasPrefix(trimmed, "#") {
			trimmed = trimmed[1:]
		}
		trimmed = strings.ToUpper(trimmed)
		if len(trimmed) != 6 {
			return ""
		}
		for _, ch := range trimmed {
			switch {
			case ch >= '0' && ch <= '9':
			case ch >= 'A' && ch <= 'F':
			default:
				return ""
			}
		}
		return trimmed
	}

	seriesFill := sanitizeRGB(chart.SeriesFillRGB)
	pointFills := make([]string, len(chart.PointFillRGB))
	for i, raw := range chart.PointFillRGB {
		pointFills[i] = sanitizeRGB(raw)
	}
	plotFill := sanitizeRGB(chart.PlotAreaFillRGB)
	chartFill := sanitizeRGB(chart.ChartAreaFillRGB)
	plotLine := sanitizeRGB(chart.PlotAreaLineRGB)
	chartLine := sanitizeRGB(chart.ChartAreaLineRGB)
	showValueDataLabels := chart.ShowValueDataLabels
	showPercentLabels := chart.ShowPercentLabels
	showCategoryInLabels := chart.ShowCategoryInLabels
	dataLabelPosition := ""
	dataLabels := ""
	if showValueDataLabels || showPercentLabels || showCategoryInLabels {
		dataLabelPosition = strings.TrimSpace(string(chart.DataLabelPosition))
		if dataLabelPosition == "" {
			dataLabelPosition = string(xlsxDataLabelPositionOutsideEnd)
		}
		showCatName := showCategoryInLabels
		showLeaderLines := chartType == xlsxChartTypePie && showPercentLabels
		dataLabels = dataLabelsXML(dataLabelPosition, showValueDataLabels, showPercentLabels, showCatName, showLeaderLines, chart.DataLabelNumberFormat)
	}

	barDirection := "col"
	if chartType == xlsxChartTypeColumn {
		direction := strings.ToLower(strings.TrimSpace(chart.BarDirection))
		if direction == "bar" {
			barDirection = "bar"
		}
	}

	const catAxisID = 52743552
	const valAxisID = 52749440

	markerSymbol := strings.TrimSpace(chart.MarkerSymbol)
	if markerSymbol == "" {
		markerSymbol = "circle"
	}
	markerSize := chart.MarkerSize
	if markerSize <= 0 {
		markerSize = 6
	}
	if markerSize > 72 {
		markerSize = 72
	}

	var series strings.Builder
	series.WriteString(`<c:ser><c:idx val="0"/><c:order val="0"/>`)
	if seriesName != "" {
		fmt.Fprintf(&series, `<c:tx><c:v>%s</c:v></c:tx>`, escapeXML(seriesName))
	}
	fmt.Fprintf(&series, `<c:cat><c:strRef><c:f>%s</c:f></c:strRef></c:cat>`, escapeXML(categoryRange))
	fmt.Fprintf(&series, `<c:val><c:numRef><c:f>%s</c:f></c:numRef></c:val>`, escapeXML(valueRange))
	if chartType == xlsxChartTypeColumn && seriesFill != "" {
		fmt.Fprintf(&series, `<c:spPr><a:solidFill><a:srgbClr val="%s"/></a:solidFill><a:ln><a:noFill/></a:ln></c:spPr>`, seriesFill)
	}
	if len(pointFills) > 0 {
		for idx, color := range pointFills {
			if color == "" {
				continue
			}
			fmt.Fprintf(&series, `<c:dPt><c:idx val="%d"/><c:spPr><a:solidFill><a:srgbClr val="%s"/></a:solidFill><a:ln><a:noFill/></a:ln></c:spPr></c:dPt>`, idx, color)
		}
	}
	if chartType == xlsxChartTypeLine {
		if seriesFill != "" {
			fmt.Fprintf(&series, `<c:spPr><a:ln><a:solidFill><a:srgbClr val="%s"/></a:solidFill></a:ln></c:spPr>`, seriesFill)
		}
		if chart.ShowMarkers {
			fmt.Fprintf(&series, `<c:marker><c:symbol val="%s"/><c:size val="%d"/>`, escapeXML(markerSymbol), markerSize)
			if seriesFill != "" {
				fmt.Fprintf(&series, `<c:spPr><a:solidFill><a:srgbClr val="%s"/></a:solidFill><a:ln><a:solidFill><a:srgbClr val="%s"/></a:solidFill></a:ln></c:spPr>`, seriesFill, seriesFill)
			}
			series.WriteString(`</c:marker>`)
		} else {
			series.WriteString(`<c:marker><c:symbol val="none"/></c:marker>`)
		}
		fmt.Fprintf(&series, `<c:smooth val="%d"/>`, boolToInt(chart.SmoothLine))
	}
	series.WriteString(`</c:ser>`)

	var chartSection strings.Builder
	switch chartType {
	case xlsxChartTypeColumn:
		varyColors := 0
		if chart.VaryColors {
			varyColors = 1
		}
		fmt.Fprintf(&chartSection, `<c:barChart><c:barDir val="%s"/><c:grouping val="clustered"/><c:varyColors val="%d"/>`, barDirection, varyColors)
		chartSection.WriteString(series.String())
		if dataLabels != "" {
			chartSection.WriteString(dataLabels)
		}
		chartSection.WriteString(`<c:overlap val="0"/>`)
		fmt.Fprintf(&chartSection, `<c:axId val="%d"/><c:axId val="%d"/></c:barChart>`, catAxisID, valAxisID)
	case xlsxChartTypePie:
		varyColors := 0
		if chart.VaryColors {
			varyColors = 1
		}
		fmt.Fprintf(&chartSection, `<c:pieChart><c:varyColors val="%d"/>`, varyColors)
		chartSection.WriteString(series.String())
		if dataLabels != "" {
			chartSection.WriteString(dataLabels)
		}
		chartSection.WriteString(`<c:firstSliceAng val="0"/>`)
		chartSection.WriteString(`</c:pieChart>`)
	default:
		varyColors := 0
		if chart.VaryColors {
			varyColors = 1
		}
		fmt.Fprintf(&chartSection, `<c:lineChart><c:grouping val="standard"/><c:varyColors val="%d"/>`, varyColors)
		chartSection.WriteString(series.String())
		if dataLabels != "" {
			chartSection.WriteString(dataLabels)
		}
		fmt.Fprintf(&chartSection, `<c:marker val="%d"/>`, boolToInt(chart.ShowMarkers))
		fmt.Fprintf(&chartSection, `<c:smooth val="%d"/>`, boolToInt(chart.SmoothLine))
		chartSection.WriteString(`<c:shape val="marker"/>`)
		fmt.Fprintf(&chartSection, `<c:axId val="%d"/><c:axId val="%d"/></c:lineChart>`, catAxisID, valAxisID)
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`)
	if chartFill != "" || chartLine != "" {
		b.WriteString(`<c:spPr>`)
		if chartFill != "" {
			fmt.Fprintf(&b, `<a:solidFill><a:srgbClr val="%s"/></a:solidFill>`, chartFill)
		}
		if chartLine != "" {
			fmt.Fprintf(&b, `<a:ln><a:solidFill><a:srgbClr val="%s"/></a:solidFill></a:ln>`, chartLine)
		} else {
			b.WriteString(`<a:ln><a:noFill/></a:ln>`)
		}
		b.WriteString(`</c:spPr>`)
	}
	b.WriteString(`<c:date1904 val="0"/><c:lang val="es-ES"/><c:roundedCorners val="0"/>`)
	b.WriteString(`<c:chart>`)
	if title != "" {
		fmt.Fprintf(&b, `<c:title><c:tx><c:rich><a:bodyPr/><a:lstStyle/><a:p><a:r><a:t>%s</a:t></a:r><a:endParaRPr lang="es-ES"/></a:p></c:rich></c:tx><c:layout/></c:title>`, escapeXML(title))
	}
	b.WriteString(`<c:autoTitleDeleted val="0"/>`)
	b.WriteString(`<c:plotArea>`)
	if chart.ManualLayout != nil {
		b.WriteString(manualLayoutXML(chart.ManualLayout))
	} else {
		b.WriteString(`<c:layout/>`)
	}
	if plotFill != "" || plotLine != "" {
		b.WriteString(`<c:spPr>`)
		if plotFill != "" {
			fmt.Fprintf(&b, `<a:solidFill><a:srgbClr val="%s"/></a:solidFill>`, plotFill)
		}
		if plotLine != "" {
			fmt.Fprintf(&b, `<a:ln><a:solidFill><a:srgbClr val="%s"/></a:solidFill></a:ln>`, plotLine)
		} else {
			b.WriteString(`<a:ln><a:noFill/></a:ln>`)
		}
		b.WriteString(`</c:spPr>`)
	}
	b.WriteString(chartSection.String())
	catAxisTitle := axisTitleXML(chart.CategoryAxisTitle)
	valAxisTitle := axisTitleXML(chart.ValueAxisTitle)
	catAxisPosition := "b"
	valAxisPosition := "l"
	if chartType == xlsxChartTypeColumn && barDirection == "bar" {
		catAxisPosition = "l"
		valAxisPosition = "b"
	}
	catAxisOrientation := "minMax"
	if chart.ReverseCategories {
		catAxisOrientation = "maxMin"
	}
	if chartType != xlsxChartTypePie {
		b.WriteString(`<c:catAx>`)
		fmt.Fprintf(&b, `<c:axId val="%d"/>`, catAxisID)
		fmt.Fprintf(&b, `<c:scaling><c:orientation val="%s"/></c:scaling>`, escapeXML(catAxisOrientation))
		fmt.Fprintf(&b, `<c:axPos val="%s"/>`, escapeXML(catAxisPosition))
		b.WriteString(`<c:majorGridlines/>`)
		b.WriteString(`<c:spPr><a:ln><a:solidFill><a:srgbClr val="000000"/></a:solidFill></a:ln></c:spPr>`)
		b.WriteString(`<c:numFmt formatCode="General" sourceLinked="1"/><c:tickLblPos val="nextTo"/>`)
		if catAxisTitle != "" {
			b.WriteString(catAxisTitle)
		}
		fmt.Fprintf(&b, `<c:crossAx val="%d"/>`, valAxisID)
		b.WriteString(`<c:crosses val="autoZero"/><c:auto val="1"/><c:lblAlgn val="ctr"/><c:lblOffset val="100"/>`)
		b.WriteString(`</c:catAx>`)
		b.WriteString(`<c:valAx>`)
		fmt.Fprintf(&b, `<c:axId val="%d"/>`, valAxisID)
		b.WriteString(`<c:scaling><c:orientation val="minMax"/></c:scaling>`)
		fmt.Fprintf(&b, `<c:axPos val="%s"/>`, escapeXML(valAxisPosition))
		b.WriteString(`<c:majorGridlines/>`)
		b.WriteString(`<c:spPr><a:ln><a:solidFill><a:srgbClr val="000000"/></a:solidFill></a:ln></c:spPr>`)
		b.WriteString(`<c:numFmt formatCode="General" sourceLinked="1"/><c:tickLblPos val="nextTo"/>`)
		if valAxisTitle != "" {
			b.WriteString(valAxisTitle)
		}
		fmt.Fprintf(&b, `<c:crossAx val="%d"/>`, catAxisID)
		b.WriteString(`<c:crossesAt val="0"/><c:crossBetween val="between"/>`)
		b.WriteString(`</c:valAx>`)
	}
	b.WriteString(`</c:plotArea>`)
	if !chart.HideLegend {
		legendPos := strings.TrimSpace(chart.LegendPosition)
		if legendPos == "" {
			legendPos = "b"
		}
		fmt.Fprintf(&b, `<c:legend><c:legendPos val="%s"/><c:layout/>`, escapeXML(legendPos))

		// Legend font size (in centipoints) if specified.
		if chart.LegendFontPt > 0 {
			sz := chart.LegendFontPt * 100
			fmt.Fprintf(&b, `<c:txPr><a:bodyPr/><a:lstStyle/><a:p><a:pPr><a:defRPr sz="%d"/></a:pPr><a:endParaRPr lang="es-ES"/></a:p></c:txPr>`, sz)
		}

		b.WriteString(`</c:legend>`)
	}
	b.WriteString(`<c:plotVisOnly val="1"/><c:dispBlanksAs val="gap"/><c:showDLblsOverMax val="0"/>`)
	b.WriteString(`</c:chart>`)
	b.WriteString(`<c:printSettings><c:pageMargins b="0.75" l="0.7" r="0.7" t="0.75" header="0.3" footer="0.3"/></c:printSettings>`)
	b.WriteString(`</c:chartSpace>`)
	return b.String()
}

func axisTitleXML(title string) string {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return ""
	}
	return fmt.Sprintf(`<c:title><c:tx><c:rich><a:bodyPr/><a:lstStyle/><a:p><a:r><a:t>%s</a:t></a:r><a:endParaRPr lang="es-ES"/></a:p></c:rich></c:tx><c:layout/></c:title>`, escapeXML(trimmed))
}

func dataLabelsXML(position string, showValue, showPercent, showCatName, showLeaderLines bool, numFmt string) string {
	if !showValue && !showPercent && !showCatName {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<c:dLbls>`)
	trimmed := strings.TrimSpace(position)
	if trimmed != "" {
		fmt.Fprintf(&b, `<c:dLblPos val="%s"/>`, escapeXML(trimmed))
	}
	numFmtTrimmed := strings.TrimSpace(numFmt)
	if numFmtTrimmed != "" {
		fmt.Fprintf(&b, `<c:numFmt formatCode="%s" sourceLinked="0"/>`, escapeXML(numFmtTrimmed))
	}
	fmt.Fprintf(&b, `<c:showLegendKey val="0"/><c:showVal val="%d"/><c:showCatName val="%d"/><c:showSerName val="0"/><c:showPercent val="%d"/><c:showBubbleSize val="0"/><c:showLeaderLines val="%d"/>`, boolToInt(showValue), boolToInt(showCatName), boolToInt(showPercent), boolToInt(showLeaderLines))
	if showLeaderLines {
		b.WriteString(`<c:leaderLines/>`)
	}
	b.WriteString(`</c:dLbls>`)
	return b.String()
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func columnName(idx int) string {
	name := ""
	for idx > 0 {
		idx--
		name = string(rune('A'+(idx%26))) + name
		idx /= 26
	}
	return name
}

var xmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	"\"", "&quot;",
	"'", "&apos;",
)

func escapeXML(s string) string {
	return xmlEscaper.Replace(s)
}

type drawingChartReference struct {
	Chart      xlsxChart
	RelID      string
	ChartIndex int
}

type xlsxSheet struct {
	Name         string
	Table        [][]string
	ColumnWidths []float64
	FreezePane   *xlsxFreezePane
	Customize    func(data *xlsxSheetData)
	Charts       []xlsxChart
	State        string
}

type xlsxFreezePane struct {
	Row    int
	Column int
}

type xlsxChartType string

const (
	xlsxChartTypeLine   xlsxChartType = "line"
	xlsxChartTypeColumn xlsxChartType = "column"
	xlsxChartTypePie    xlsxChartType = "pie"
)

type xlsxDataLabelPosition string

const (
	xlsxDataLabelPositionOutsideEnd xlsxDataLabelPosition = "outEnd"
	xlsxDataLabelPositionTop        xlsxDataLabelPosition = "t"
)

type xlsxChart struct {
	Title                 string
	SeriesName            string
	Type                  xlsxChartType
	BarDirection          string
	CategoryRange         string
	ValueRange            string
	CategoryAxisTitle     string
	ValueAxisTitle        string
	Anchor                xlsxChartAnchor
	EditAs                string
	LockMoveResize        bool
	SeriesFillRGB         string
	PointFillRGB          []string
	PlotAreaFillRGB       string
	ChartAreaFillRGB      string
	PlotAreaLineRGB       string
	ChartAreaLineRGB      string
	ShowValueDataLabels   bool
	ShowPercentLabels     bool
	DataLabelPosition     xlsxDataLabelPosition
	ShowCategoryInLabels  bool
	DataLabelNumberFormat string
	LegendPosition        string
	HideLegend            bool
	LegendFontPt          int
	VaryColors            bool
	SmoothLine            bool
	ShowMarkers           bool
	MarkerSymbol          string
	MarkerSize            int
	ReverseCategories     bool
	ManualLayout          *xlsxManualLayout
	// ZIndex controla el orden de apilamiento (mayor = se dibuja después)
	ZIndex int
}

type xlsxManualLayout struct {
	LayoutTarget string // "outer" o "inner"
	XMode        string // "factor"
	YMode        string // "factor"
	WMode        string // "factor"
	HMode        string // "factor"
	X            float64
	Y            float64
	W            float64
	H            float64
}

type xlsxChartAnchor struct {
	FromCol    int
	FromColOff int
	FromRow    int
	FromRowOff int
	ToCol      int
	ToColOff   int
	ToRow      int
	ToRowOff   int
}

func excelColumnWidthFromChars(chars float64) float64 {
	if chars <= 0 {
		return 0
	}
	pixels := chars*7 + 5
	return pixels / 96.0
}

func excelColumnWidthFromInches(inches float64) float64 {
	if inches <= 0 {
		return 0
	}
	const pixelsPerInch = 96.0
	pixels := inches * pixelsPerInch
	width := (pixels - 5.0) / 7.0
	if width < 0 {
		width = 0
	}
	return math.Round(width*100) / 100
}

func isNumeric(val string) bool {
	if strings.TrimSpace(val) == "" {
		return false
	}
	if _, err := strconv.ParseFloat(val, 64); err == nil {
		return true
	}
	return false
}
