package collector

// Protocol mode markers (line-based, sent by remote script). A section lasts until
// the next marker; ModeEnd ends one when no other section follows right away.
const (
	ModeLoadAvg   = "M LOADAVG"
	ModeMemStats  = "M MEMSTATS"
	ModeNetStats  = "M NETSTATS"
	ModeDiskStats = "M DISKSTATS"
	ModeCPUStats  = "M CPUSTATS"
	ModeEnd       = "M END"
)
