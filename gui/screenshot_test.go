//go:build windows

package main

import (
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	user32                 = syscall.NewLazyDLL("user32.dll")
	gdi32                  = syscall.NewLazyDLL("gdi32.dll")
	ole32                  = syscall.NewLazyDLL("ole32.dll")
	findWindow             = user32.NewProc("FindWindowW")
	getWindowRect          = user32.NewProc("GetWindowRect")
	getWindowDC            = user32.NewProc("GetWindowDC")
	releaseDC              = user32.NewProc("ReleaseDC")
	printWindow            = user32.NewProc("PrintWindow")
	createCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	createCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	selectObject           = gdi32.NewProc("SelectObject")
	deleteObject           = gdi32.NewProc("DeleteObject")
	deleteDC               = gdi32.NewProc("DeleteDC")
	getDIBits              = gdi32.NewProc("GetDIBits")
	coInitializeEx         = ole32.NewProc("CoInitializeEx")
)

// coinitApartmentThreaded is how a thread joins COM one call at a time.
const coinitApartmentThreaded = 2

// renderFullContent makes PrintWindow return what the window's contents
// show, WebView2's included, rather than only its frame.
const renderFullContent = 2

type rect struct{ left, top, right, bottom int32 }

// bitmapInfo is the Windows BITMAPINFO: its header, and no colour table for
// 32 bits a pixel.
type bitmapInfo struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	sizeImage     uint32
	xPels, yPels  int32
	colorsUsed    uint32
	colorsNeeded  uint32
}

// shoot saves what the window with that title shows, frame included, as a
// PNG. It is what lets a test that opens a window leave a picture of what it
// saw.
func shoot(path, title string) error {
	name, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return err
	}
	hwnd, _, _ := findWindow.Call(0, uintptr(unsafe.Pointer(name)))
	if hwnd == 0 {
		return fmt.Errorf("no window titled %q", title)
	}
	var r rect
	if ok, _, _ := getWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return errors.New("GetWindowRect failed")
	}
	width, height := int(r.right-r.left), int(r.bottom-r.top)
	if width <= 0 || height <= 0 {
		return fmt.Errorf("the window is %dx%d, so there is nothing to capture", width, height)
	}

	screen, _, _ := getWindowDC.Call(hwnd)
	defer releaseDC.Call(hwnd, screen)
	memory, _, _ := createCompatibleDC.Call(screen)
	defer deleteDC.Call(memory)
	bitmap, _, _ := createCompatibleBitmap.Call(screen, uintptr(width), uintptr(height))
	defer deleteObject.Call(bitmap)
	previous, _, _ := selectObject.Call(memory, bitmap)
	if ok, _, err := printWindow.Call(hwnd, memory, renderFullContent); ok == 0 {
		selectObject.Call(memory, previous)
		return fmt.Errorf("PrintWindow: %w", err)
	}
	// A bitmap that is selected into a DC can't be read, so put the old one back.
	selectObject.Call(memory, previous)

	info := bitmapInfo{width: int32(width), height: -int32(height), planes: 1, bits: 32}
	info.size = uint32(unsafe.Sizeof(info))
	pixels := make([]byte, width*height*4)
	if n, _, _ := getDIBits.Call(memory, bitmap, 0, uintptr(height), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&info)), 0); n == 0 {
		return errors.New("GetDIBits returned nothing")
	}

	// Windows gives blue, green, red, unused; a PNG wants red, green, blue, opaque.
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := 0; i+3 < len(pixels); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = pixels[i+2], pixels[i+1], pixels[i], 0xff
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
