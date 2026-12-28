package main

/*
#cgo LDFLAGS: -framework ApplicationServices
#include <ApplicationServices/ApplicationServices.h>

// Puntos por centímetro de la pantalla donde está el cursor; 0 si se desconoce.
static double cursorPointsPerCm(void) {
	CGDirectDisplayID display = CGMainDisplayID();
	CGEventRef event = CGEventCreate(NULL);
	if (event != NULL) {
		CGDirectDisplayID found;
		uint32_t count = 0;
		if (CGGetDisplaysWithPoint(CGEventGetLocation(event), 1, &found, &count) == kCGErrorSuccess && count > 0) {
			display = found;
		}
		CFRelease(event);
	}
	double mm = CGDisplayScreenSize(display).width;
	return mm > 0 ? CGDisplayBounds(display).size.width / (mm / 10) : 0;
}

static int accessibilityTrusted(void) { return AXIsProcessTrusted() ? 1 : 0; }
*/
import "C"

// pixelsPerCm usa el tamaño físico que la pantalla comunica a macOS.
func pixelsPerCm() float64 {
	if density := float64(C.cursorPointsPerCm()); density > 0 {
		return density
	}
	return fallbackPixelsPerCm
}

// canMoveMouse indica si macOS ha concedido el permiso de Accesibilidad; sin
// él, los movimientos se ignoran sin devolver ningún error.
func canMoveMouse() bool {
	return C.accessibilityTrusted() != 0
}
