package winsys

import (
	"syscall"
	"time"
)

// The signature of every exported function of the power, session, memory,
// device, disk, runtime, listener, TCP table, file size and network adapter
// bindings.
//
// This file has no build constraint, so it compiles against the Windows code
// and against the code for other systems. When a function is missing on one
// side, or has another signature there, the tests of that side do not
// compile. The file is also the check that the power plan writes exist: no
// test calls them on Windows, because they change a setting of the machine.
var (
	_ func(string) (*PowerRequest, error)                                  = CreatePowerRequest
	_ func(*PowerRequest, PowerRequestType) error                          = (*PowerRequest).Set
	_ func(*PowerRequest, PowerRequestType) error                          = (*PowerRequest).Clear
	_ func(*PowerRequest) error                                            = (*PowerRequest).Close
	_ func() (time.Duration, error)                                        = IdleTime
	_ func() (SessionInfo, error)                                          = Session
	_ func() (PowerStatus, error)                                          = SystemPowerStatus
	_ func() (string, error)                                               = ActivePowerScheme
	_ func(string, PowerTimeoutSetting, PowerSource) (PowerTimeout, error) = ReadPowerTimeout
	_ func(string, PowerActionSetting, PowerSource) (PowerAction, error)   = ReadPowerAction
	_ func(string, PowerTimeoutSetting, PowerSource, PowerTimeout) error   = WritePowerTimeout
	_ func(string, PowerActionSetting, PowerSource, PowerAction) error     = WritePowerAction
	_ func() (PowerCapabilities, error)                                    = SystemPowerCapabilities
	_ func(PowerTimeoutSetting, PowerSource) (bool, error)                 = PowerTimeoutSetByPolicy
	_ func(PowerActionSetting, PowerSource) (bool, error)                  = PowerActionSetByPolicy
	_ func() (PowerMode, error)                                            = EffectivePowerMode
	_ func() (time.Duration, error)                                        = Uptime
	_ func(*Process) (PowerThrottling, error)                              = (*Process).PowerThrottling
	_ func(*Process, PowerThrottling) error                                = (*Process).SetPowerThrottling
	_ func(*Process) (PriorityClass, error)                                = (*Process).PriorityClass
	_ func() ([]GPUProcessMemory, error)                                   = GPUProcessMemories
	_ func(*Process) (uint64, error)                                       = (*Process).WorkingSetBytes
	_ func() (MemoryStatus, error)                                         = Memory
	_ func() ([]PageFileSetting, error)                                    = PageFileSettings
	_ func() ([]string, error)                                             = ExistingPageFiles
	_ func() (DeviceInfo, error)                                           = Device
	_ func() (WindowsVersion, error)                                       = OSVersion
	_ func(string) (DiskSpace, error)                                      = DiskFreeSpace
	_ func() (VCRuntime, error)                                            = VCRuntimeARM64
	_ func() (WebView2Runtime, error)                                      = WebView2
	_ func(string, string, syscall.RawConn) error                          = ControlExclusive
	_ func() ([]TCPListener, error)                                        = TCPListeners
	_ func(string) (uint64, error)                                         = FileSizeOnDisk
	_ func() ([]NetAdapter, error)                                         = NetAdapters
	_ func(uintptr) (func() error, error)                                  = ConsoleEchoOff
	_ func(uintptr) (bool, error)                                          = IsConsole
)
