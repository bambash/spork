package winsys

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows"
)

// netClass is GUID_DEVCLASS_NET of devguid.h: the setup class of the network
// adapters, physical and virtual.
var netClass = windows.GUID{Data1: 0x4d36e972, Data2: 0xe325, Data3: 0x11ce,
	Data4: [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18}}

// NetAdapters returns the network adapters that are present, at most
// MaxNetAdapters, each with the problem that Windows records for it.
//
// It reads the device information set of the network class with
// DIGCF_PRESENT, so an adapter that was removed is left out, and the status
// of each device node with CM_Get_DevNode_Status. It only reads: it opens no
// adapter and changes no device. The bindings of x/sys/windows size every
// structure and buffer of these calls.
func NetAdapters() ([]NetAdapter, error) {
	set, err := windows.SetupDiGetClassDevsEx(&netClass, "", 0, windows.DIGCF_PRESENT, 0, "")
	if err != nil {
		return nil, fmt.Errorf("list the network adapters: %w", err)
	}
	defer func() { _ = set.Close() }()
	var adapters []NetAdapter
	for i := range MaxNetAdapters {
		data, err := set.EnumDeviceInfo(i)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read network adapter %d: %w", i, err)
		}
		var status, problem uint32
		err = windows.CM_Get_DevNode_Status(&status, &problem, data.DevInst, 0)
		if errors.Is(err, windows.CR_NO_SUCH_DEVNODE) {
			// The adapter went away after the list was made.
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read the status of network adapter %d: %w", i, err)
		}
		adapter := NetAdapter{Description: cutDescription(adapterText(set, data))}
		if status&windows.DN_HAS_PROBLEM != 0 {
			adapter.HasProblem = true
			adapter.ProblemCode = problem
		}
		adapters = append(adapters, adapter)
	}
	return adapters, nil
}

// adapterText returns the name that Device Manager shows for an adapter: the
// friendly name when Windows holds one, and the device description
// otherwise. It returns an empty text when Windows holds neither.
func adapterText(set windows.DevInfo, data *windows.DevInfoData) string {
	for _, property := range []windows.SPDRP{windows.SPDRP_FRIENDLYNAME, windows.SPDRP_DEVICEDESC} {
		value, err := set.DeviceRegistryProperty(data, property)
		if err != nil {
			continue
		}
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}
