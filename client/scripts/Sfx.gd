# Sound, synthesised.
#
# The client ships no audio assets, so every sound here is generated into an
# AudioStreamGenerator at runtime -- the same decision as the level-up chime it
# absorbed, and the same one as the procedural metin stone and the procedural
# ground textures. It keeps the repo free of binaries whose licensing would have
# to be argued about before the art direction is even settled.
#
# None of it is subtle. What a hit sound has to do is tell you the swing landed.
extends Node

const MIX_RATE := 22050.0

# One player per voice, so a hit during the level-up chime does not cut it off.
var _voices: Array[AudioStreamPlayer] = []
var _next_voice := 0

const LEVEL_NOTES := [523.25, 659.25, 783.99]
const NOTE_SECONDS := 0.15


func _ready() -> void:
	for i in 4:
		var player := AudioStreamPlayer.new()
		var gen := AudioStreamGenerator.new()
		gen.mix_rate = MIX_RATE
		gen.buffer_length = 0.6
		player.stream = gen
		add_child(player)
		_voices.append(player)


func play_level_up() -> void:
	_play(func(playback: AudioStreamGeneratorPlayback):
		var frames := int(MIX_RATE * NOTE_SECONDS)
		var phase := 0.0
		for note in LEVEL_NOTES:
			var step: float = TAU * note / MIX_RATE
			for i in frames:
				var envelope := 1.0 - float(i) / float(frames)
				var sample := sin(phase) * 0.25 * envelope
				playback.push_frame(Vector2(sample, sample))
				phase += step)


# A short noise burst under a falling tone: the noise is the impact and the tone
# is the weight behind it.
func play_hit() -> void:
	_play(func(playback: AudioStreamGeneratorPlayback):
		var frames := int(MIX_RATE * 0.13)
		var phase := 0.0
		for i in frames:
			var t := float(i) / float(frames)
			var envelope: float = pow(1.0 - t, 2.5)
			var tone: float = sin(phase) * 0.5
			var noise := randf_range(-1.0, 1.0) * 0.5
			var sample := (tone + noise) * 0.28 * envelope
			playback.push_frame(Vector2(sample, sample))
			phase += TAU * lerpf(220.0, 90.0, t) / MIX_RATE)


# Two quick rising blips, so picking something up is audibly not a hit.
func play_pickup() -> void:
	_play(func(playback: AudioStreamGeneratorPlayback):
		var frames := int(MIX_RATE * 0.05)
		var phase := 0.0
		for note in [880.0, 1320.0]:
			var step: float = TAU * note / MIX_RATE
			for i in frames:
				var envelope := 1.0 - float(i) / float(frames)
				var sample := sin(phase) * 0.16 * envelope
				playback.push_frame(Vector2(sample, sample))
				phase += step)


# The ambient bed. A low drone with a fifth above it and a slow beat between two
# detuned partials, looped by refilling the buffer as it drains -- an
# AudioStreamGenerator holds well under a second, so a pad has to be generated
# continuously rather than played.
#
# It is quiet and it is boring on purpose. Its job is to stop the world sounding
# switched off, not to be music; real music is an asset decision that belongs
# with the art direction.
const AMBIENT_ROOT := 55.0
const AMBIENT_GAIN := 0.055

var _ambient: AudioStreamPlayer = null
var _ambient_playback: AudioStreamGeneratorPlayback = null
var _ambient_phase := 0.0


func start_ambient() -> void:
	if _ambient != null:
		return
	_ambient = AudioStreamPlayer.new()
	var gen := AudioStreamGenerator.new()
	gen.mix_rate = MIX_RATE
	gen.buffer_length = 0.5
	_ambient.stream = gen
	add_child(_ambient)
	_ambient.play()


func stop_ambient() -> void:
	# The playback reference has to be dropped explicitly. It is a RefCounted
	# held across frames, and a tree torn down while it is alive leaves Godot
	# reporting a leaked ObjectDB instance at exit -- which `make client-test`
	# prints on every run, so it is not something to leave as background noise.
	_ambient_playback = null
	if _ambient != null:
		_ambient.stop()


func _exit_tree() -> void:
	stop_ambient()


func _process(_delta: float) -> void:
	if _ambient == null or not _ambient.playing:
		# Stopped, or never started. Asking a stopped player for its playback is
		# an engine error, not a no-op.
		return
	if _ambient_playback == null:
		# Fetched lazily rather than straight after play(): the playback does not
		# exist until the stream has actually started, and it stays null for good
		# in a headless run with no output device.
		_ambient_playback = _ambient.get_stream_playback() as AudioStreamGeneratorPlayback
		if _ambient_playback == null:
			return
	var playback := _ambient_playback
	var frames := playback.get_frames_available()
	if frames <= 0:
		return
	for i in frames:
		var t := _ambient_phase / MIX_RATE
		# Root, a fifth, and a partial detuned by a fraction of a hertz. The
		# detune is what makes it drift instead of sitting still.
		var sample := sin(TAU * AMBIENT_ROOT * t) * 0.6
		sample += sin(TAU * AMBIENT_ROOT * 1.5 * t) * 0.3
		sample += sin(TAU * (AMBIENT_ROOT * 2.0 + 0.27) * t) * 0.2
		# A slow swell, so the level is never quite constant.
		var swell := 0.75 + 0.25 * sin(TAU * t / 11.0)
		var value := sample * AMBIENT_GAIN * swell
		playback.push_frame(Vector2(value, value))
		_ambient_phase += 1.0


# _play fills the next free voice. A headless run has no output device and
# get_stream_playback returns null; everything above still runs, and the caller
# never has to care.
func _play(fill: Callable) -> void:
	if _voices.is_empty():
		return
	var player := _voices[_next_voice]
	_next_voice = (_next_voice + 1) % _voices.size()
	player.play()
	var playback := player.get_stream_playback() as AudioStreamGeneratorPlayback
	if playback == null:
		return
	fill.call(playback)
