// One experience pearl.
//
// The reference shows experience not as a bar but as a row of round gauges that
// fill left to right -- two gold and two dark in the screenshot, a character
// half way through its level. Each is a disc with a rim; `fill` is how much of
// this one is lit, so the row as a whole reads as a quarter-by-quarter gauge.
shader_type canvas_item;

uniform float fill : hint_range(0.0, 1.0) = 0.0;
uniform vec4 lit : source_color = vec4(0.95, 0.78, 0.25, 1.0);
uniform vec4 dark : source_color = vec4(0.10, 0.09, 0.09, 1.0);
uniform vec4 rim : source_color = vec4(0.52, 0.41, 0.19, 1.0);

void fragment() {
	vec2 p = UV * 2.0 - 1.0;
	float r = length(p);
	if (r > 1.0) {
		discard;
	}

	// Fills from the bottom, like the orbs the original uses elsewhere.
	vec4 col = UV.y > (1.0 - fill) ? lit : dark;

	// A highlight up and left, so it reads as a bead rather than a disc.
	col.rgb += smoothstep(0.5, 0.0, length(p - vec2(-0.3, -0.35))) * 0.22;
	col.rgb *= mix(1.0, 0.55, smoothstep(0.6, 1.0, r));

	col = mix(col, rim, smoothstep(0.80, 0.92, r));
	col.a *= 1.0 - smoothstep(0.97, 1.0, r);
	COLOR = col;
}
