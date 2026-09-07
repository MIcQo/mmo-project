// The radar's round frame.
//
// Metin2's minimap is a disc with a metal rim, not a square, and that shape is
// most of what makes it recognisable at a glance. The map itself is rendered as
// a square crop of the collision grid; this masks it to a circle and draws the
// rim, which is cheaper and sharper than shipping a frame texture -- and the
// client has no UI art to ship one from.
shader_type canvas_item;

uniform vec4 rim : source_color = vec4(0.55, 0.43, 0.20, 1.0);
uniform vec4 backing : source_color = vec4(0.05, 0.05, 0.06, 1.0);
uniform float rim_width : hint_range(0.0, 0.2) = 0.055;

void fragment() {
	vec2 p = UV * 2.0 - 1.0;
	float r = length(p);
	if (r > 1.0) {
		discard;
	}

	vec4 map = texture(TEXTURE, UV);
	// Nothing has been drawn yet: show the backing rather than a transparent
	// hole, so an empty radar reads as a radar.
	vec4 col = mix(backing, map, map.a);

	// A faint vignette, so the disc reads as inset rather than as a sticker.
	col.rgb *= mix(1.0, 0.6, smoothstep(0.55, 1.0, r));

	float inner = 1.0 - rim_width;
	col = mix(col, rim, smoothstep(inner - 0.02, inner, r));
	col.a = 1.0 - smoothstep(0.985, 1.0, r);

	COLOR = col;
}
