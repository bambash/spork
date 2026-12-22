package machine

// memoryKindOf says whether the GPU of a profile shares the memory of the CPU.
// It reads the system, the architecture, the Linux part and the GPUs, and
// never the verdict or a device name, so that a change of the verdict cannot
// change this value. The first row that matches wins.
//
// The rows are inferences from the machines that Spork knows, and they are
// not measured on every machine: row 2 and row 5 are the ones that the
// decision D1450 names. An x86-64 machine with unified memory would fall under
// row 2 and read "discrete" here.
func memoryKindOf(profile Profile) MemoryKind {
	arm := profile.Architecture == ArchARM64
	switch {
	case profile.GPU == nil:
		// Nothing to judge: no GPU reports a memory size.
		return MemoryKindUnknown
	case profile.Architecture == ArchAMD64 && (profile.OS == OSWindows || profile.OS == OSLinux):
		// Inference: the NVIDIA devices with unified memory that Spork knows
		// are Arm devices. Not measured on an x86-64 machine.
		return MemoryDiscrete
	case arm && len(profile.OtherGPUs) > 0:
		// The GPU is the one with the largest memory, and it can be an
		// external GPU. The profile cannot tell the two.
		return MemoryKindUnknown
	case arm && profile.OS == OSWindows:
		// Windows on Arm with one GPU: the RTX Spark rule of the verdict.
		return MemoryUnified
	case arm && profile.OS == OSLinux && profile.Linux != nil && profile.Linux.WSL2:
		// Inference, not measured: WSL2 on Windows on Arm is the machine of the
		// row above.
		return MemoryUnified
	default:
		// A Linux Arm64 machine can have either kind, and Spork does not
		// tell them apart yet.
		return MemoryKindUnknown
	}
}
