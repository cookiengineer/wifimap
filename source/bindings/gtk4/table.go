package gtk4

/*
#include <stdint.h>
#include <stdlib.h>

extern void *gtk4TableNew(void);
extern void gtk4TableSetColumns(void *table, int count, const char **titles, const int *widths, const int *rightAligned);
extern void gtk4TableSetRows(void *table, int columnCount, int rowCount, const char **values);
extern void gtk4TableOnColumnClicked(void *table, uintptr_t handle);
extern void gtk4TableOnRowActivated(void *table, uintptr_t handle);
extern int gtk4TableGetSelectedRow(void *table);
extern void gtk4TableSetSelectedRow(void *table, int index);
extern void gtk4TableSetSortIndicator(void *table, int activeColumn, int ascending);
extern int gtk4TableGetScrollOffset(void *table);
extern void gtk4TableSetScrollOffset(void *table, int offset);
*/
import "C"

import (
	"runtime/cgo"
	"unsafe"
)

// TableColumn configures one column of a Table.
type TableColumn struct {
	Title        string
	MinimumWidth int
	RightAligned bool
}

// Table wraps a virtualized GtkTreeView inside a scrolled window. Rows are
// plain strings owned by Go; sorting is performed by Go and the model is
// rebuilt in sorted order.
type Table struct {
	Widget
	columnCount int
}

func TableNew() *Table {
	return &Table{Widget: Widget{ptr: C.gtk4TableNew()}}
}

func (t *Table) SetColumns(columns []TableColumn) {
	t.columnCount = len(columns)
	titles := make([]*C.char, len(columns))
	widths := make([]C.int, len(columns))
	rightAligned := make([]C.int, len(columns))
	for index, column := range columns {
		titles[index] = C.CString(column.Title)
		widths[index] = C.int(column.MinimumWidth)
		if column.RightAligned {
			rightAligned[index] = 1
		}
	}
	defer func() {
		for _, title := range titles {
			C.free(unsafe.Pointer(title))
		}
	}()
	if len(columns) == 0 {
		C.gtk4TableSetColumns(t.ptr, 0, nil, nil, nil)
		return
	}
	C.gtk4TableSetColumns(t.ptr, C.int(len(columns)), (**C.char)(unsafe.Pointer(&titles[0])), (*C.int)(unsafe.Pointer(&widths[0])), (*C.int)(unsafe.Pointer(&rightAligned[0])))
}

func (t *Table) SetRows(rows [][]string) {
	flat := make([]string, 0, len(rows)*t.columnCount)
	for _, row := range rows {
		for column := 0; column < t.columnCount; column++ {
			if column < len(row) {
				flat = append(flat, row[column])
			} else {
				flat = append(flat, "")
			}
		}
	}
	values := make([]*C.char, len(flat))
	for index, value := range flat {
		values[index] = C.CString(value)
	}
	defer func() {
		for _, value := range values {
			C.free(unsafe.Pointer(value))
		}
	}()
	if len(values) == 0 {
		C.gtk4TableSetRows(t.ptr, C.int(t.columnCount), 0, nil)
		return
	}
	C.gtk4TableSetRows(t.ptr, C.int(t.columnCount), C.int(len(rows)), (**C.char)(unsafe.Pointer(&values[0])))
}

func (t *Table) OnColumnClicked(callback func(column int)) {
	handle := cgo.NewHandle(callback)
	C.gtk4TableOnColumnClicked(t.ptr, C.uintptr_t(uintptr(handle)))
}

func (t *Table) OnRowActivated(callback func(row int)) {
	handle := cgo.NewHandle(callback)
	C.gtk4TableOnRowActivated(t.ptr, C.uintptr_t(uintptr(handle)))
}

func (t *Table) SelectedRow() int {
	return int(C.gtk4TableGetSelectedRow(t.ptr))
}

func (t *Table) SetSelectedRow(row int) {
	C.gtk4TableSetSelectedRow(t.ptr, C.int(row))
}

func (t *Table) ScrollOffset() int {
	return int(C.gtk4TableGetScrollOffset(t.ptr))
}

func (t *Table) SetScrollOffset(offset int) {
	C.gtk4TableSetScrollOffset(t.ptr, C.int(offset))
}

func (t *Table) SetSortIndicator(column int, ascending bool) {
	value := C.int(0)
	if ascending {
		value = 1
	}
	C.gtk4TableSetSortIndicator(t.ptr, C.int(column), value)
}
