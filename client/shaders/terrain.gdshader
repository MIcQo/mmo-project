// Heightmap terrain.
//
// The mesh is a flat, heavily subdivided PlaneMesh; every vertex reads its Y
// from height_tex here rather than being baked on the CPU. That keeps the
// client's 262k-vertex field free of per-frame work and, more importantly,
// keeps one source of truth for the ground: Terrain.gd samples the same bytes
// for entity placement, so a character never floats or sinks relative to what
// is drawn.
//
// NORMAL is computed here in vertex(), from four taps of the same texture.
// Reconstructing it in fragment() would put it in view space and invert the
// lighting -- the classic way this shader goes wrong.
shader_type spatial;

uniform sampler2D height_tex : filter_linear, repeat_disable;
// The server's collision grid, one texel per tile: R blocked, G water,
// B safezone. Terrain that ignored it would draw grass over a wall.
uniform sampler2D splat_tex : filter_nearest, repeat_disable;

uniform sampler2D grass_tex : filter_linear, repeat_enable;
uniform sampler2D dirt_tex : filter_linear, repeat_enable;
uniform sampler2D rock_tex : filter_linear, repeat_enable;
uniform sampler2D sand_tex : filter_linear, repeat_enable;

uniform vec2 map_extent = vec2(512.0, 512.0); // world units
uniform float tile_size = 1.0;
uniform vec2 texel = vec2(0.001953125); // 1/512, set for real from Terrain.gd
uniform float water_level = -0.75;
uniform float detail_scale = 0.09;
uniform float macro_scale = 0.004;

varying vec3 v_world;
varying float v_height;
varying float v_slope;
varying vec3 v_attr;

vec2 height_uv(vec2 local_xz) {
	return local_xz / map_extent + 0.5;
}

void vertex() {
	vec2 uv = height_uv(VERTEX.xz);
	VERTEX.y = texture(height_tex, uv).r;

	// Central differences. The vertical term carries 2*tile_size because the
	// taps are one tile apart on each side.
	float hl = texture(height_tex, uv - vec2(texel.x, 0.0)).r;
	float hr = texture(height_tex, uv + vec2(texel.x, 0.0)).r;
	float hd = texture(height_tex, uv - vec2(0.0, texel.y)).r;
	float hu = texture(height_tex, uv + vec2(0.0, texel.y)).r;
	vec3 n = normalize(vec3(hl - hr, 2.0 * tile_size, hd - hu));
	NORMAL = n;

	v_slope = clamp(1.0 - n.y, 0.0, 1.0);
	v_height = VERTEX.y;
	v_attr = texture(splat_tex, uv).rgb;
	v_world = (MODEL_MATRIX * vec4(VERTEX, 1.0)).xyz;
}

// Two octaves at very different scales, so a repeating tile does not read as a
// grid from the air. Cheap, and it is the difference between "textured" and
// "tiled".
vec3 layer(sampler2D tex, vec2 world_xz) {
	vec3 detail = texture(tex, world_xz * detail_scale).rgb;
	vec3 macro = texture(tex, world_xz * macro_scale).rgb;
	return mix(detail, macro, 0.35);
}

void fragment() {
	vec2 world_xz = v_world.xz;

	vec3 grass = layer(grass_tex, world_xz);
	vec3 dirt = layer(dirt_tex, world_xz);
	vec3 rock = layer(rock_tex, world_xz);
	vec3 sand = layer(sand_tex, world_xz);

	// Slope decides most of it: flat ground is grass, a hillside wears through
	// to dirt, and anything genuinely steep is rock.
	vec3 albedo = mix(grass, dirt, smoothstep(0.08, 0.30, v_slope));
	albedo = mix(albedo, rock, smoothstep(0.30, 0.55, v_slope));

	// Then the grid overrides it where the server has an opinion. A blocked
	// tile is rock whatever its slope, so a wall never looks like a lawn.
	albedo = mix(albedo, rock, v_attr.r);

	// A sandy margin at the waterline, and riverbed under it.
	//
	// The band is deliberately narrow. A wide one looks reasonable in isolation
	// and is wrong everywhere: mapgen flattens the whole town to height 0, which
	// sits inside any generous band, so the entire starting area came out the
	// colour of beach.
	float shore = 1.0 - smoothstep(water_level, water_level + 0.6, v_height);
	albedo = mix(albedo, sand, clamp(shore + v_attr.g * 0.7, 0.0, 1.0));

	ALBEDO = albedo;
	ROUGHNESS = 0.95;
	SPECULAR = 0.05;
}
