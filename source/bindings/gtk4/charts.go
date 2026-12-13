package gtk4

/*
#include <stdint.h>
#include <stdlib.h>

extern void *gtk4HistoryGraphNew(void);
extern void gtk4HistoryGraphSetSeries(void *graph, int series, const double *values, int count);
extern void gtk4HistoryGraphSetMax(void *graph, double maximum);
extern void gtk4HistoryGraphSetTitle(void *graph, const char *title);
extern void gtk4HistoryGraphSetValueText(void *graph, const char *text);

extern void *gtk4BarChartNew(void);
extern void gtk4BarChartSetData(void *chart, int count, const char **labels, const double *values);
extern void gtk4BarChartSetValueText(void *chart, const char *text);
*/
import "C"

import "unsafe"

type HistoryGraph struct {
	Widget
}

func HistoryGraphNew() *HistoryGraph {
	return &HistoryGraph{Widget: Widget{ptr: C.gtk4HistoryGraphNew()}}
}

func (g *HistoryGraph) SetSeries(series int, values []float64) {
	if series < 0 || series > 2 {
		return
	}
	if len(values) == 0 {
		C.gtk4HistoryGraphSetSeries(g.ptr, C.int(series), nil, 0)
		return
	}
	buffer := make([]C.double, len(values))
	for index, value := range values {
		buffer[index] = C.double(value)
	}
	C.gtk4HistoryGraphSetSeries(g.ptr, C.int(series), (*C.double)(unsafe.Pointer(&buffer[0])), C.int(len(buffer)))
}

func (g *HistoryGraph) SetMax(maximum float64) {
	C.gtk4HistoryGraphSetMax(g.ptr, C.double(maximum))
}

func (g *HistoryGraph) SetTitle(title string) {
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	C.gtk4HistoryGraphSetTitle(g.ptr, cTitle)
}

func (g *HistoryGraph) SetValueText(text string) {
	cText := C.CString(text)
	defer C.free(unsafe.Pointer(cText))
	C.gtk4HistoryGraphSetValueText(g.ptr, cText)
}

type BarChart struct {
	Widget
}

func BarChartNew() *BarChart {
	return &BarChart{Widget: Widget{ptr: C.gtk4BarChartNew()}}
}

func (c *BarChart) SetValueText(text string) {
	cText := C.CString(text)
	defer C.free(unsafe.Pointer(cText))
	C.gtk4BarChartSetValueText(c.ptr, cText)
}

func (c *BarChart) SetData(labels []string, values []float64) {
	count := len(labels)
	if len(values) < count {
		count = len(values)
	}
	if count == 0 {
		C.gtk4BarChartSetData(c.ptr, 0, nil, nil)
		return
	}
	cLabels := make([]*C.char, count)
	cValues := make([]C.double, count)
	for index := 0; index < count; index++ {
		cLabels[index] = C.CString(labels[index])
		cValues[index] = C.double(values[index])
	}
	defer func() {
		for _, label := range cLabels {
			C.free(unsafe.Pointer(label))
		}
	}()
	C.gtk4BarChartSetData(c.ptr, C.int(count), (**C.char)(unsafe.Pointer(&cLabels[0])), (*C.double)(unsafe.Pointer(&cValues[0])))
}
