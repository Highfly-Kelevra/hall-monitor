package pad

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// The functions of Windows that the standard library doesn't offer.
var (
	kernel32              = systemDLL("kernel32.dll")
	createEvent           = kernel32.NewProc("CreateEventW")
	deviceIoControl       = kernel32.NewProc("DeviceIoControl")
	getOverlappedResult   = kernel32.NewProc("GetOverlappedResult")
	setPriorityClass      = kernel32.NewProc("SetPriorityClass")
	setProcessInformation = kernel32.NewProc("SetProcessInformation")
	getImageName          = kernel32.NewProc("QueryFullProcessImageNameW")

	cfgmgr32             = systemDLL("cfgmgr32.dll")
	getInterfaceListSize = cfgmgr32.NewProc("CM_Get_Device_Interface_List_SizeW")
	getInterfaceList     = cfgmgr32.NewProc("CM_Get_Device_Interface_ListW")
	getInterfaceProperty = cfgmgr32.NewProc("CM_Get_Device_Interface_PropertyW")
	locateNode           = cfgmgr32.NewProc("CM_Locate_DevNodeW")
	getParent            = cfgmgr32.NewProc("CM_Get_Parent")
	getChild             = cfgmgr32.NewProc("CM_Get_Child")
	getSibling           = cfgmgr32.NewProc("CM_Get_Sibling")
	getNodeID            = cfgmgr32.NewProc("CM_Get_Device_IDW")
	getNodeProperty      = cfgmgr32.NewProc("CM_Get_DevNode_PropertyW")
	removeNode           = cfgmgr32.NewProc("CM_Query_And_Remove_SubTreeW")
	setUpNode            = cfgmgr32.NewProc("CM_Setup_DevNode")
)

// systemDLL loads a library from the system folder only. Otherwise Windows would first look
// next to this program, and in a download folder there could be anything.
func systemDLL(name string) *syscall.LazyDLL {
	return syscall.NewLazyDLL(filepath.Join(os.Getenv("SystemRoot"), "System32", name))
}

// Access rights that a request to a driver needs.
const (
	readAccess  = 1
	writeAccess = 2
)

// controlCode returns the number of a request, like the macro CTL_CODE of Windows.
func controlCode(deviceType, function, access uint32) uint32 {
	return deviceType<<16 | access<<14 | function<<2
}

// device is an open connection to a driver.
type device struct {
	handle syscall.Handle
}

func openDevice(path string) (*device, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, err
	}
	return &device{handle}, nil
}

// call sends a request to the driver and waits for the answer. Either of them can be nil.
func (d *device) call(code uint32, request, answer any) error {
	var in, out []byte
	var err error
	if request != nil {
		if in, err = binary.Append(nil, binary.LittleEndian, request); err != nil {
			return err
		}
	}
	if answer != nil {
		out = make([]byte, binary.Size(answer))
	}
	received, err := d.exchange(code, in, out)
	if err != nil || answer == nil {
		return err
	}
	if received < len(out) {
		return fmt.Errorf("the driver answered with %d instead of %d bytes", received, len(out))
	}
	_, err = binary.Decode(out, binary.LittleEndian, answer)
	return err
}

// readList asks for a list of strings.
func (d *device) readList(code uint32) ([]string, error) {
	return readList(func(out []byte) (int, error) { return d.exchange(code, nil, out) })
}

// readList asks for the length of the list first. A buffer that is large enough for everything
// would be simpler, but HidHide turns it down.
func readList(ask func(out []byte) (int, error)) ([]string, error) {
	length, err := ask(nil)
	if err != nil {
		return nil, err
	}
	answer := make([]byte, length)
	if _, err := ask(answer); err != nil {
		return nil, err
	}
	list := make([]uint16, length/2)
	_, err = binary.Decode(answer, binary.LittleEndian, list)
	return splitStrings(list), err
}

// exchange sends bytes to the driver, waits for its answer and returns how long that is.
//
// Some drivers answer only when something happens. Other requests don't have to wait for that,
// because the device is opened for overlapped access.
func (d *device) exchange(code uint32, in, out []byte) (int, error) {
	event, _, err := createEvent.Call(0, 0, 0, 0)
	if event == 0 {
		return 0, err
	}
	defer syscall.CloseHandle(syscall.Handle(event))
	overlapped := &syscall.Overlapped{HEvent: syscall.Handle(event)}

	// The driver writes to this memory while the function already waits, so it must not move.
	// Call makes sure of that for all pointers that are converted right in its arguments.
	var received uint32
	ok, _, err := deviceIoControl.Call(uintptr(d.handle), uintptr(code),
		uintptr(unsafe.Pointer(unsafe.SliceData(in))), uintptr(len(in)),
		uintptr(unsafe.Pointer(unsafe.SliceData(out))), uintptr(len(out)),
		uintptr(unsafe.Pointer(&received)), uintptr(unsafe.Pointer(overlapped)))
	if ok == 0 && err == syscall.ERROR_IO_PENDING {
		ok, _, err = getOverlappedResult.Call(uintptr(d.handle),
			uintptr(unsafe.Pointer(overlapped)), uintptr(unsafe.Pointer(&received)), 1)
	}
	if ok == 0 {
		return 0, err
	}
	return int(received), nil
}

// cancel ends all requests that still wait for an answer.
func (d *device) cancel() { syscall.CancelIoEx(d.handle, nil) }

// close ends the connection. After that, all requests fail.
func (d *device) close() {
	syscall.CloseHandle(d.handle)
	d.handle = syscall.InvalidHandle
}

// interfaces returns the paths of all connected devices that offer an interface.
func interfaces(class syscall.GUID) []string {
	var size uint32
	if code, _, _ := getInterfaceListSize.Call(uintptr(unsafe.Pointer(&size)),
		uintptr(unsafe.Pointer(&class)), 0, 0); code != 0 || size == 0 {
		return nil
	}
	list := make([]uint16, size)
	if code, _, _ := getInterfaceList.Call(uintptr(unsafe.Pointer(&class)), 0,
		uintptr(unsafe.Pointer(&list[0])), uintptr(size), 0); code != 0 {
		return nil
	}
	return splitStrings(list)
}

// propertyKey identifies a property of a device.
type propertyKey struct {
	category syscall.GUID
	id       uint32
}

var (
	// instanceIDKey is DEVPKEY_Device_InstanceId.
	instanceIDKey = propertyKey{
		syscall.GUID{Data1: 0x78c34fc8, Data2: 0x104a, Data3: 0x4aca, Data4: [8]byte{0x9e, 0xa4, 0x52, 0x4d, 0x52, 0x99, 0x6e, 0x57}},
		256,
	}
	// stackKey is DEVPKEY_Device_Stack.
	stackKey = propertyKey{
		syscall.GUID{Data1: 0x540b947e, Data2: 0x8b40, Data3: 0x45bc, Data4: [8]byte{0xa8, 0xa2, 0x6a, 0x0b, 0x89, 0x4c, 0xbd, 0xa2}},
		14,
	}
)

// instanceOf returns the name under which Windows knows the device behind an interface.
func instanceOf(path string) string {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	var kind uint32
	buffer := make([]uint16, 512)
	size := uint32(len(buffer) * 2)
	if code, _, _ := getInterfaceProperty.Call(uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&instanceIDKey)), uintptr(unsafe.Pointer(&kind)),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)), 0); code != 0 {
		return ""
	}
	return syscall.UTF16ToString(buffer)
}

// node is a device in the device tree. Zero means that there is none.
type node uint32

func nodeOf(instance string) (n node) {
	name, err := syscall.UTF16PtrFromString(instance)
	if err != nil {
		return 0
	}
	if code, _, _ := locateNode.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(name)), 0); code != 0 {
		return 0
	}
	return n
}

// relative follows one connection in the device tree.
func (n node) relative(find *syscall.LazyProc) (found node) {
	if code, _, _ := find.Call(uintptr(unsafe.Pointer(&found)), uintptr(n), 0); code != 0 {
		return 0
	}
	return found
}

func (n node) instance() string {
	buffer := make([]uint16, 256)
	if code, _, _ := getNodeID.Call(uintptr(n), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0); code != 0 {
		return ""
	}
	return syscall.UTF16ToString(buffer)
}

// drivers returns the drivers that work on a device together, for example \Driver\HidHide. Requests
// of programs go through them from the first to the last.
func (n node) drivers() []string {
	var kind uint32
	buffer := make([]uint16, 2048)
	size := uint32(len(buffer) * 2)
	if code, _, _ := getNodeProperty.Call(uintptr(n), uintptr(unsafe.Pointer(&stackKey)),
		uintptr(unsafe.Pointer(&kind)), uintptr(unsafe.Pointer(&buffer[0])),
		uintptr(unsafe.Pointer(&size)), 0); code != 0 {
		return nil
	}
	return splitStrings(buffer)
}

// family returns the instance of a device and those of everything below it.
func (n node) family() (all []string) {
	if name := n.instance(); name != "" {
		all = append(all, name)
	}
	for child := n.relative(getChild); child != 0; child = child.relative(getSibling) {
		all = append(all, child.family()...)
	}
	return all
}

// restart removes a device and everything below it, and sets it up again, as if somebody had
// pulled the plug for a moment. Programs that use the device lose it. Only administrators and
// services can do that.
func (n node) restart() error {
	const noMessage, stayRemoved, ready = 1, 2, 0
	var reason uint32
	who := make([]uint16, 260)
	if code, _, _ := removeNode.Call(uintptr(n), uintptr(unsafe.Pointer(&reason)),
		uintptr(unsafe.Pointer(&who[0])), uintptr(len(who)), noMessage|stayRemoved); code != 0 {
		return fmt.Errorf("the device can't be removed: error %#x, reason %d, %q",
			code, reason, syscall.UTF16ToString(who))
	}
	if code, _, _ := setUpNode.Call(uintptr(n), ready); code != 0 {
		return fmt.Errorf("the device can't be set up again: error %#x", code)
	}
	return nil
}

// programName returns the path of this program the way drivers see it, without a drive letter:
// \Device\HarddiskVolume3\Program Files\Hall Monitor\hall-monitor.exe
func programName() string {
	const native = 1
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return ""
	}
	buffer := make([]uint16, 1024)
	size := uint32(len(buffer))
	getImageName.Call(uintptr(self), native, uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)))
	return syscall.UTF16ToString(buffer)
}

// splitStrings splits a list in which every string ends with a zero.
func splitStrings(list []uint16) (all []string) {
	for {
		end := slices.Index(list, 0)
		if end <= 0 {
			return all
		}
		all = append(all, syscall.UTF16ToString(list[:end]))
		list = list[end+1:]
	}
}

// joinStrings is the opposite of splitStrings. The list ends with one more zero.
func joinStrings(all []string) (list []uint16) {
	if len(all) == 0 {
		return []uint16{0, 0}
	}
	for _, s := range all {
		list = append(list, utf16.Encode([]rune(s))...)
		list = append(list, 0)
	}
	return append(list, 0)
}
