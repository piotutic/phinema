package settings

// The declared settings. Adding one here makes it appear in the API and the
// Settings page; the code that uses it reads it with Get, and live settings
// apply changes with Watch.

var (
	groupPlayback = group("playback", "Playback")
	groupCache    = group("cache", "Cache")
	groupMetadata = group("metadata", "Metadata")
	groupTorrent  = group("torrent", "BitTorrent")
	groupServer   = group("server", "Server")
)

// The player reads the Playback settings; they are shared by every device.
// Volume and speed are per device and stay in the browser.

// autoplayNext starts the next episode when one ends, after a countdown.
var autoplayNext = declare(decl{
	Key: "playback.autoplay_next", Type: typeBool, Group: groupPlayback,
	Label: "Play next episode",
	Help:  "Starts the next episode after a short countdown.",
	Env:   "PHINEMA_AUTOPLAY_NEXT",
}, true)

// skipSeconds is how far the skip buttons and arrow keys jump.
var skipSeconds = declare(decl{
	Key: "playback.skip_seconds", Type: typeInt, Group: groupPlayback,
	Label: "Skip length",
	Help:  "How far skip back, skip forward and the arrow keys jump.",
	Unit:  "s", Min: ptr(5), Max: ptr(120), Step: ptr(5),
	Env: "PHINEMA_SKIP_SECONDS",
}, 10)

var (
	subtitleRules = trackLanguage("a language code such as en or pt-BR, or empty")
	audioRules    = trackLanguage("a language code such as en or ja, or empty")
)

// subtitleLanguage turns on the subtitles in that language when a video
// starts; empty leaves them off.
var subtitleLanguage = declare(decl{
	Key: "playback.subtitle_language", Type: typeString, Group: groupPlayback,
	Label: "Subtitle language",
	Help:  "Shows subtitles in this language when there are some, for example en or pt-BR. Empty is off.",
	Env:   "PHINEMA_SUBTITLE_LANGUAGE",
	Parse: subtitleRules.parse, Repair: subtitleRules.repair,
}, "")

// audioLanguage picks the audio track in that language; empty keeps the
// file's default. Another track than the default plays through a
// conversion where the browser cannot switch tracks itself.
var audioLanguage = declare(decl{
	Key: "playback.audio_language", Type: typeString, Group: groupPlayback,
	Label: "Audio language",
	Help:  "Plays the audio track in this language, for example en or ja. Empty keeps the file's default.",
	Env:   "PHINEMA_AUDIO_LANGUAGE",
	Parse: audioRules.parse, Repair: audioRules.repair,
}, "")

// subtitleSize is the size of subtitle text, relative to the video.
var subtitleSize = declare(decl{
	Key: "playback.subtitle_size", Type: typeEnum, Group: groupPlayback,
	Label: "Subtitle size",
	Options: []Option{
		{Value: "small", Label: "Small"},
		{Value: "medium", Label: "Medium"},
		{Value: "large", Label: "Large"},
		{Value: "huge", Label: "Extra large"},
	},
	Env: "PHINEMA_SUBTITLE_SIZE",
}, "medium")

// Conversion lets the player have files the browser cannot play converted
// on the fly with ffmpeg.
var Conversion = declare(decl{
	Key: "playback.conversion", Type: typeBool, Group: groupPlayback,
	Label: "Convert when needed",
	Help:  "Converts video or sound the browser can't play while it plays. Turn off on a machine too slow for it.",
	Env:   "PHINEMA_CONVERSION",
}, true)

// MaxConversions caps how many conversions run at once.
var MaxConversions = declare(decl{
	Key: "playback.max_conversions", Type: typeInt, Group: groupPlayback,
	Label: "Simultaneous conversions",
	Help:  "Each one keeps a processor core or more busy.",
	Min:   ptr(1), Max: ptr(8), Step: ptr(1),
	Env: "PHINEMA_MAX_CONVERSIONS",
}, 2)

// HardwareEncoding lets conversions encode on the machine's video hardware
// (Intel, AMD, Nvidia or Apple) where ffmpeg can drive it.
var HardwareEncoding = declare(decl{
	Key: "playback.hardware_encoding", Type: typeBool, Group: groupPlayback,
	Label: "Convert on the graphics chip",
	Help:  "Uses the machine's video hardware to convert, when it has some that works, which keeps the processor free. Turn off if converted video looks wrong.",
	Env:   "PHINEMA_HARDWARE_ENCODING",
}, true)

// Quality is the picture quality the player starts with. Below Original,
// videos taller than it are converted to it.
var Quality = declare(decl{
	Key: "playback.quality", Type: typeEnum, Group: groupPlayback,
	Label: "Default quality",
	Help:  "Lower qualities convert the video, for slow networks.",
	Options: []Option{
		{Value: "original", Label: "Original"},
		{Value: "1080p", Label: "1080p"},
		{Value: "720p", Label: "720p"},
		{Value: "480p", Label: "480p"},
	},
	Env: "PHINEMA_QUALITY",
}, "original")

// CacheLimitGB is how large the download cache may grow, in GiB.
var CacheLimitGB = declare(decl{
	Key: "cache.limit_gb", Type: typeNumber, Group: groupCache,
	Label: "Cache limit",
	Help:  "Past this size, the least recently watched items leave the disk. They stay in your library.",
	Unit:  "GB", Min: ptr(1),
	Env: "PHINEMA_CACHE_LIMIT_GB",
}, 20.0)

// Preload is how many upcoming episodes and unwatched titles have their
// first minutes downloaded before anyone plays them; 0 turns that off.
var Preload = declare(decl{
	Key: "cache.preload", Type: typeInt, Group: groupCache,
	Label: "Keep ready to play",
	Help:  "Downloads the first minutes of this many next episodes and newest unwatched titles ahead of time, so they start at once. 0 is off.",
	Min:   ptr(0), Max: ptr(10), Step: ptr(1),
	Env: "PHINEMA_PRELOAD",
}, 3)

// TMDBKey is the credential for TMDB, the metadata service: either a v3 API
// key or a v4 read access token. Without it Phinema makes no metadata
// requests at all.
var TMDBKey = declare(decl{
	Key: "metadata.tmdb_key", Type: typeSecret, Group: groupMetadata,
	Label: "TMDB API key",
	Help:  "Fetches posters, descriptions and cast. Sends the titles in your library to TMDB. Free key at themoviedb.org.",
	Env:   "PHINEMA_TMDB_KEY",
}, "")

// MetadataLanguage is the language titles, overviews and episode names are
// fetched in.
var MetadataLanguage = declare(decl{
	Key: "metadata.language", Type: typeString, Group: groupMetadata,
	Label: "Metadata language",
	Help:  "For example en-US or pt-BR.",
	Env:   "PHINEMA_METADATA_LANGUAGE",
	// TMDB takes an ISO 639-1 language with an optional ISO 3166-1 country.
	Parse: tmdbLanguage.parse, Repair: tmdbLanguage.repair,
}, "en-US")

// PeerPort is the port other BitTorrent clients connect to. 0 picks a random
// free port at startup.
var PeerPort = declare(decl{
	Key: "torrent.peer_port", Type: typeInt, Group: groupTorrent,
	Label: "Peer port",
	Help:  "Forward it on your router for more peers. 0 picks a random port.",
	Min:   ptr(0), Max: ptr(65535), Step: ptr(1),
	Env: "PHINEMA_PEER_PORT", Restart: true,
}, 42069)

// Seed keeps uploading data that is already in the cache.
var Seed = declare(decl{
	Key: "torrent.seed", Type: typeBool, Group: groupTorrent,
	Label: "Seed",
	Help:  "Keep sharing what is in the cache.",
	Env:   "PHINEMA_SEED", Restart: true,
}, true)

// UploadLimitKBps caps upload speed in KiB/s; 0 is unlimited.
var UploadLimitKBps = declare(decl{
	Key: "torrent.upload_limit_kbps", Type: typeInt, Group: groupTorrent,
	Label: "Upload limit",
	Help:  "0 is unlimited.",
	Unit:  "KB/s", Min: ptr(0), Step: ptr(1),
	Env: "PHINEMA_UPLOAD_LIMIT_KBPS",
}, 0)

// DownloadLimitKBps caps download speed in KiB/s; 0 is unlimited.
var DownloadLimitKBps = declare(decl{
	Key: "torrent.download_limit_kbps", Type: typeInt, Group: groupTorrent,
	Label: "Download limit",
	Help:  "0 is unlimited. Too low and video stalls.",
	Unit:  "KB/s", Min: ptr(0), Step: ptr(1),
	Env: "PHINEMA_DOWNLOAD_LIMIT_KBPS",
}, 0)

// AllowedHosts lists extra Host header values the server accepts, comma
// separated. "*" accepts any host.
var AllowedHosts = declare(decl{
	Key: "server.allowed_hosts", Type: typeString, Group: groupServer,
	Label: "Allowed hosts",
	Help:  "Extra hostnames Phinema may be opened under, comma separated. * allows any.",
	Env:   "PHINEMA_ALLOWED_HOSTS",
}, "")

// Listen is the address the web server listens on.
var Listen = declare(decl{
	Key: "server.listen", Type: typeString, Group: groupServer,
	Label: "Listen address",
	Env:   "PHINEMA_LISTEN", EnvOnly: true,
}, ":8080")

// DataDir holds the cache and the database.
var DataDir = declare(decl{
	Key: "server.data_dir", Type: typeString, Group: groupServer,
	Label: "Data directory",
	Env:   "PHINEMA_DATA", EnvOnly: true,
}, "data")

// Offline starts the engine without DHT, trackers or port forwarding, on
// loopback only. A development aid.
var Offline = declare(decl{
	Key: "server.offline", Type: typeBool, Group: groupServer,
	Label: "Offline mode",
	Help:  "No DHT or trackers. For development.",
	Env:   "PHINEMA_OFFLINE", EnvOnly: true,
}, false)

func ptr(f float64) *float64 { return &f }
