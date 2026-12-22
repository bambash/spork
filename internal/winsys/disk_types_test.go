package winsys

import "testing"

func TestDiskSpaceOf(t *testing.T) {
	const block = 4096
	tests := []struct {
		name                     string
		blockSize, blocks, avail uint64
		want                     DiskSpace
		wantErr                  bool
	}{
		{name: "a normal file system", blockSize: block, blocks: 1000, avail: 250,
			want: DiskSpace{FreeBytes: 250 * block, TotalBytes: 1000 * block}},
		{name: "no available block", blockSize: block, blocks: 1000, avail: 0,
			want: DiskSpace{FreeBytes: 0, TotalBytes: 1000 * block}},
		{name: "block size of zero", blockSize: 0, blocks: 1000, avail: 250, wantErr: true},
		{name: "a total that overflows", blockSize: 1 << 40, blocks: 1 << 30, avail: 1, wantErr: true},
		{name: "more available than blocks", blockSize: block, blocks: 10, avail: 11, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := diskSpaceOf(tt.blockSize, tt.blocks, tt.avail)
			if (err != nil) != tt.wantErr {
				t.Fatalf("diskSpaceOf error = %v, want error %t", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("diskSpaceOf = %+v, want %+v", got, tt.want)
			}
		})
	}
}
