//go:build cgo

package session

/*
#include <stdlib.h>
#ifdef __GLIBC__
#include <malloc.h>
static void trim_heap(void) { malloc_trim(0); }
#else
static void trim_heap(void) {}
#endif
*/
import "C"

// trimHeap gives the memory of closed sessions back to the system.
// The C library otherwise keeps it, and the process grows with every replaced model.
func trimHeap() { C.trim_heap() }
