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
