// The river surface: one flat plane at the level mapgen carved the bed against.
//
// It is deliberately not a physical water simulation. What it has to do is make
// the river read as water from the orbit camera's height -- so: a fresnel edge,
// two normal layers scrolling against each other, and enough transparency that
// the sand of the bed shows through near the banks.
shader_type spatial;
render_mode blend_mix, depth_draw_always, cull_disabled;

uniform sampler2D wave_tex : filter_linear, repeat_enable;
uniform vec3 shallow_color : source_color = vec3(0.16, 0.42, 0.45);
uniform vec3 deep_color : source_color = vec3(0.04, 0.13, 0.22);
uniform float wave_scale = 0.06;
uniform float wave_speed = 0.03;

void fragment() {
	vec2 uv = UV * 512.0 * wave_scale;
	vec2 drift = vec2(TIME * wave_speed, TIME * wave_speed * 0.6);

	// Two layers pulling in different directions; a single scrolling texture
	// reads as a sliding photograph rather than as moving water.
	vec3 a = texture(wave_tex, uv + drift).rgb;
	vec3 b = texture(wave_tex, uv * 1.7 - drift * 1.3).rgb;
	float ripple = (a.r + b.r) * 0.5;

	float fresnel = pow(1.0 - clamp(dot(NORMAL, VIEW), 0.0, 1.0), 3.0);

	ALBEDO = mix(deep_color, shallow_color, ripple * 0.6 + fresnel * 0.4);
	NORMAL_MAP = vec3(a.r, b.r, 1.0);
	NORMAL_MAP_DEPTH = 0.35;
	ROUGHNESS = 0.08;
	SPECULAR = 0.6;
	ALPHA = clamp(0.55 + fresnel * 0.4, 0.0, 0.95);
}
