package settings

// The declared settings. Adding one here makes it appear in the API and the
// Settings page; the code that uses it reads it with Get, and live settings
// apply changes with Watch.

var (
	groupCache   = group("cache", "Cache")
	groupTorrent = group("torrent", "BitTorrent")
	groupServer  = group("server", "Server")
)

// CacheLimitGB is how large the download cache may grow, in GiB.
var CacheLimitGB = declare(Def{
	Key: "cache.limit_gb", Type: Number, Group: groupCache,
	Label: "Cache limit",
	Help: "When the cache grows past this limit, the least recently watched items that are not kept " +
		"are removed from disk; they stay in your library and download again when you play them.",
	Unit: "GB", Min: ptr(1),
	Env: "PHINEMA_CACHE_LIMIT_GB",
}, 20.0)

// PeerPort is the port other BitTorrent clients connect to. 0 picks a random
// free port at startup.
var PeerPort = declare(Def{
	Key: "torrent.peer_port", Type: Int, Group: groupTorrent,
	Label: "Peer port",
	Help:  "The port other BitTorrent clients connect to. Forward it on your router for more peers. 0 picks a random port.",
	Min:   ptr(0), Max: ptr(65535), Step: ptr(1),
	Env: "PHINEMA_PEER_PORT", Restart: true,
}, 42069)

// Seed keeps uploading data that is already in the cache.
var Seed = declare(Def{
	Key: "torrent.seed", Type: Bool, Group: groupTorrent,
	Label: "Seed",
	Help:  "Keep sharing what is in the cache with other peers. When off, Phinema uploads nothing.",
	Env:   "PHINEMA_SEED", Restart: true,
}, true)

// UploadLimitKBps caps upload speed in KiB/s; 0 is unlimited.
var UploadLimitKBps = declare(Def{
	Key: "torrent.upload_limit_kbps", Type: Int, Group: groupTorrent,
	Label: "Upload limit",
	Help:  "0 means unlimited.",
	Unit:  "KB/s", Min: ptr(0), Step: ptr(1),
	Env: "PHINEMA_UPLOAD_LIMIT_KBPS",
}, 0)

// DownloadLimitKBps caps download speed in KiB/s; 0 is unlimited.
var DownloadLimitKBps = declare(Def{
	Key: "torrent.download_limit_kbps", Type: Int, Group: groupTorrent,
	Label: "Download limit",
	Help:  "0 means unlimited. Video stalls if this is below its bitrate.",
	Unit:  "KB/s", Min: ptr(0), Step: ptr(1),
	Env: "PHINEMA_DOWNLOAD_LIMIT_KBPS",
}, 0)

// AllowedHosts lists extra Host header values the server accepts, comma
// separated. "*" accepts any host.
var AllowedHosts = declare(Def{
	Key: "server.allowed_hosts", Type: String, Group: groupServer,
	Label: "Allowed hosts",
	Help: "Extra hostnames Phinema may be opened under, comma separated. IP addresses, localhost " +
		"and .local or .lan names always work. * allows any name.",
	Env: "PHINEMA_ALLOWED_HOSTS",
}, "")

// Listen is the address the web server listens on.
var Listen = declare(Def{
	Key: "server.listen", Type: String, Group: groupServer,
	Label: "Listen address",
	Env:   "PHINEMA_LISTEN", EnvOnly: true,
}, ":8080")

// DataDir holds the cache and the database.
var DataDir = declare(Def{
	Key: "server.data_dir", Type: String, Group: groupServer,
	Label: "Data directory",
	Env:   "PHINEMA_DATA", EnvOnly: true,
}, "data")

// Offline starts the engine without DHT, trackers or port forwarding, on
// loopback only. A development aid.
var Offline = declare(Def{
	Key: "server.offline", Type: Bool, Group: groupServer,
	Label: "Offline mode",
	Help:  "No DHT, trackers or port forwarding; peers only on this machine. For development.",
	Env:   "PHINEMA_OFFLINE", EnvOnly: true,
}, false)

func ptr(f float64) *float64 { return &f }
