// The HP and SP orbs on the bottom bar.
//
// A radial glass ball that fills from the bottom, which is the single most
// recognisable piece of Metin2's interface. Drawn rather than textured: the
// client ships no UI art, and a circle with a waterline is exactly the kind of
// thing a shader does better than a PNG anyway.
shader_type canvas_item;

uniform float fill : hint_range(0.0, 1.0) = 1.0;
uniform vec4 liquid : source_color = vec4(0.72, 0.12, 0.12, 1.0);
uniform vec4 empty_color : source_color = vec4(0.06, 0.05, 0.05, 0.92);
uniform vec4 rim : source_color = vec4(0.55, 0.43, 0.20, 1.0);
uniform float time_scale = 1.4;

void fragment() {
	vec2 p = UV * 2.0 - 1.0;
	float r = length(p);
	if (r > 1.0) {
		discard;
	}

	// A shallow wave on the surface, so a half-full orb reads as liquid rather
	// than as a progress bar bent into a circle.
	float wave = sin(UV.x * 18.0 + TIME * time_scale) * 0.012
		+ sin(UV.x * 7.0 - TIME * time_scale * 0.6) * 0.008;
	float surface = (1.0 - fill) + wave;
	vec4 col = UV.y > surface ? liquid : empty_color;

	// Specular highlight up and to the left, and a darkened edge, which is what
	// makes it read as a sphere rather than a disc.
	float highlight = smoothstep(0.55, 0.0, length(p - vec2(-0.32, -0.38)));
	col.rgb += highlight * 0.28;
	col.rgb *= mix(1.0, 0.45, smoothstep(0.55, 1.0, r));

	// The metal ring.
	float edge = smoothstep(0.86, 0.94, r) * (1.0 - smoothstep(0.985, 1.0, r));
	col = mix(col, rim, edge);
	col.a *= 1.0 - smoothstep(0.985, 1.0, r);

	COLOR = col;
}
