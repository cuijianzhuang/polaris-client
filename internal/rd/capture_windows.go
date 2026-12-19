//go:build windows

package rd

// DXGI Desktop Duplication capture (docs/native-capture.md P1),
// pure syscall COM — no cgo, no new dependencies. Frames are
// copied through a staging texture into BGRA system memory for
// the ffmpeg encoder pipe; GPU-texture-to-encoder is P3.

import (
	"context"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	d3d11                 = windows.NewLazySystemDLL("d3d11.dll")
	procD3D11CreateDevice = d3d11.NewProc("D3D11CreateDevice")
	iidIDXGIDevice        = windows.GUID{Data1: 0x54ec77fa, Data2: 0x1377, Data3: 0x44e6, Data4: [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}
	iidIDXGIOutput1       = windows.GUID{Data1: 0x00cddea8, Data2: 0x939b, Data3: 0x4b83, Data4: [8]byte{0xa3, 0x40, 0xa6, 0x85, 0x22, 0x66, 0x66, 0xcc}}
	iidID3D11Texture2D    = windows.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
)

const (
	d3dDriverTypeHardware = 1
	d3d11SDKVersion       = 7

	dxgiFormatB8G8R8A8Unorm = 87
	d3d11UsageStaging       = 3
	d3d11CPUAccessRead      = 0x20000
	d3d11MapRead            = 1

	hrDXGIErrorWaitTimeout = 0x887A0027
	hrDXGIErrorAccessLost  = 0x887A0026
)

// COM vtable call helper: obj is an interface pointer whose
// first word points at the vtable.
func comCall(obj uintptr, index int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(index)*unsafe.Sizeof(uintptr(0))))
	all := append([]uintptr{obj}, args...)
	r, _, _ := syscall.SyscallN(fn, all...)
	return r
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, 2) // IUnknown::Release
	}
}

func comQI(obj uintptr, iid *windows.GUID) (uintptr, error) {
	var out uintptr
	hr := comCall(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if hr != 0 || out == 0 {
		return 0, fmt.Errorf("QueryInterface hr=0x%08x", uint32(hr))
	}
	return out, nil
}

type dxgiCapture struct {
	device  uintptr // ID3D11Device
	ctx     uintptr // ID3D11DeviceContext
	dup     uintptr // IDXGIOutputDuplication
	staging uintptr // ID3D11Texture2D (staging)
	w, h    int
	frame   []byte
}

func (c *dxgiCapture) Size() (int, int) { return c.w, c.h }

func (c *dxgiCapture) Close() {
	comRelease(c.staging)
	comRelease(c.dup)
	comRelease(c.ctx)
	comRelease(c.device)
	*c = dxgiCapture{}
}

type dxgiOutduplDesc struct {
	Width, Height           uint32
	RefreshNum, RefreshDen  uint32
	Format                  uint32
	ScanlineOrdering        uint32
	Scaling                 uint32
	Rotation                uint32
	DesktopImageInSysMemory int32
}

type d3d11Texture2DDesc struct {
	Width, Height  uint32
	MipLevels      uint32
	ArraySize      uint32
	Format         uint32
	SampleCount    uint32
	SampleQuality  uint32
	Usage          uint32
	BindFlags      uint32
	CPUAccessFlags uint32
	MiscFlags      uint32
}

type dxgiOutduplFrameInfo struct {
	LastPresentTime           int64
	LastMouseUpdateTime       int64
	AccumulatedFrames         uint32
	RectsCoalesced            int32
	ProtectedContentMaskedOut int32
	PointerPositionX          int32
	PointerPositionY          int32
	PointerVisible            int32
	TotalMetadataBufferSize   uint32
	PointerShapeBufferSize    uint32
}

type d3d11MappedSubresource struct {
	PData      uintptr
	RowPitch   uint32
	DepthPitch uint32
}

func newRawCapture(display int) (rawCapture, error) {
	var device, ctx uintptr
	hr, _, _ := procD3D11CreateDevice.Call(0, d3dDriverTypeHardware, 0, 0,
		0, 0, d3d11SDKVersion,
		uintptr(unsafe.Pointer(&device)), 0, uintptr(unsafe.Pointer(&ctx)))
	if hr != 0 || device == 0 {
		return nil, fmt.Errorf("D3D11CreateDevice hr=0x%08x", uint32(hr))
	}
	c := &dxgiCapture{device: device, ctx: ctx}
	fail := func(err error) (rawCapture, error) {
		c.Close()
		return nil, err
	}
	dxgiDev, err := comQI(device, &iidIDXGIDevice)
	if err != nil {
		return fail(err)
	}
	defer comRelease(dxgiDev)
	var adapter uintptr
	if hr := comCall(dxgiDev, 7, uintptr(unsafe.Pointer(&adapter))); hr != 0 || adapter == 0 { // GetAdapter
		return fail(fmt.Errorf("IDXGIDevice::GetAdapter hr=0x%08x", uint32(hr)))
	}
	defer comRelease(adapter)
	var output uintptr
	if hr := comCall(adapter, 7, uintptr(display), uintptr(unsafe.Pointer(&output))); hr != 0 || output == 0 { // EnumOutputs
		return fail(fmt.Errorf("EnumOutputs(%d) hr=0x%08x", display, uint32(hr)))
	}
	defer comRelease(output)
	output1, err := comQI(output, &iidIDXGIOutput1)
	if err != nil {
		return fail(err)
	}
	defer comRelease(output1)
	var dup uintptr
	if hr := comCall(output1, 22, device, uintptr(unsafe.Pointer(&dup))); hr != 0 || dup == 0 { // DuplicateOutput
		return fail(fmt.Errorf("DuplicateOutput hr=0x%08x", uint32(hr)))
	}
	c.dup = dup
	var desc dxgiOutduplDesc
	comCall(dup, 7, uintptr(unsafe.Pointer(&desc))) // GetDesc
	c.w, c.h = int(desc.Width), int(desc.Height)
	if c.w <= 0 || c.h <= 0 {
		return fail(fmt.Errorf("duplication size %dx%d", c.w, c.h))
	}
	// Staging texture for CPU readback.
	td := d3d11Texture2DDesc{
		Width: uint32(c.w), Height: uint32(c.h), MipLevels: 1, ArraySize: 1,
		Format: dxgiFormatB8G8R8A8Unorm, SampleCount: 1,
		Usage: d3d11UsageStaging, CPUAccessFlags: d3d11CPUAccessRead,
	}
	var staging uintptr
	if hr := comCall(device, 5, uintptr(unsafe.Pointer(&td)), 0, uintptr(unsafe.Pointer(&staging))); hr != 0 || staging == 0 { // CreateTexture2D
		return fail(fmt.Errorf("CreateTexture2D(staging) hr=0x%08x", uint32(hr)))
	}
	c.staging = staging
	c.frame = make([]byte, c.w*c.h*4)
	return c, nil
}

func (c *dxgiCapture) Next(ctx context.Context) ([]byte, bool, error) {
	var info dxgiOutduplFrameInfo
	var resource uintptr
	hr := comCall(c.dup, 8, 0, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&resource))) // AcquireNextFrame(0ms)
	if uint32(hr) == hrDXGIErrorWaitTimeout {
		return nil, true, nil
	}
	if hr != 0 {
		if uint32(hr) == hrDXGIErrorAccessLost {
			return nil, false, fmt.Errorf("DXGI access lost (secure desktop or display change)")
		}
		return nil, false, fmt.Errorf("AcquireNextFrame hr=0x%08x", uint32(hr))
	}
	defer comCall(c.dup, 14) // ReleaseFrame
	tex, err := comQI(resource, &iidID3D11Texture2D)
	comRelease(resource)
	if err != nil {
		return nil, false, err
	}
	defer comRelease(tex)
	comCall(c.ctx, 47, c.staging, tex) // CopyResource
	var mapped d3d11MappedSubresource
	if hr := comCall(c.ctx, 14, c.staging, 0, d3d11MapRead, 0, uintptr(unsafe.Pointer(&mapped))); hr != 0 { // Map
		return nil, false, fmt.Errorf("Map hr=0x%08x", uint32(hr))
	}
	rowBytes := c.w * 4
	for y := 0; y < c.h; y++ {
		src := unsafe.Slice((*byte)(unsafe.Pointer(mapped.PData+uintptr(y)*uintptr(mapped.RowPitch))), rowBytes)
		copy(c.frame[y*rowBytes:], src)
	}
	comCall(c.ctx, 15, c.staging, 0) // Unmap
	return c.frame, false, nil
}
