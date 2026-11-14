#+build darwin
package metal

// SHADER is the painter's Metal source, compiled when a painter is created so the build needs no Metal toolchain.
// One instance is one quad. Positions are in backing pixels, and the vertex stage grows the quad by a pixel so the
// signed-distance edge has room to antialias. Output is premultiplied alpha, which the blend state composites.
SHADER :: `
#include <metal_stdlib>
using namespace metal;

struct Instance {
	float4 rect;
	float4 clip;
	float4 fill;
	float4 border_color;
	float radius;
	float border;
	float2 pad;
};

struct Varying {
	float4 position [[position]];
	float2 pixel;
	uint instance [[flat]];
};

vertex Varying quad_vertex(uint vid [[vertex_id]], uint iid [[instance_id]],
                           constant Instance *instances [[buffer(0)]], constant float2 &viewport [[buffer(1)]]) {
	Instance q = instances[iid];
	float2 corner = float2(vid & 1, vid >> 1);
	float2 pixel = mix(q.rect.xy - 1.0, q.rect.xy + q.rect.zw + 1.0, corner);
	Varying out;
	out.position = float4(pixel.x / viewport.x * 2.0 - 1.0, 1.0 - pixel.y / viewport.y * 2.0, 0.0, 1.0);
	out.pixel = pixel;
	out.instance = iid;
	return out;
}

static float rounded_distance(float2 p, float2 half_size, float radius) {
	float2 d = abs(p) - half_size + radius;
	return length(max(d, 0.0)) + min(max(d.x, d.y), 0.0) - radius;
}

fragment float4 quad_fragment(Varying in [[stage_in]], constant Instance *instances [[buffer(0)]]) {
	Instance q = instances[in.instance];
	if (in.pixel.x < q.clip.x || in.pixel.y < q.clip.y || in.pixel.x >= q.clip.x + q.clip.z || in.pixel.y >= q.clip.y + q.clip.w) {
		discard_fragment();
	}
	float2 half_size = q.rect.zw * 0.5;
	float2 p = in.pixel - (q.rect.xy + half_size);
	float radius = min(q.radius, min(half_size.x, half_size.y));
	float outer = clamp(0.5 - rounded_distance(p, half_size, radius), 0.0, 1.0);
	float4 fill = float4(q.fill.rgb * q.fill.a, q.fill.a);
	float4 color = fill;
	if (q.border > 0.0) {
		float inner = all(half_size > q.border) ? clamp(0.5 - rounded_distance(p, half_size - q.border, max(radius - q.border, 0.0)), 0.0, 1.0) : 0.0;
		float4 border = float4(q.border_color.rgb * q.border_color.a, q.border_color.a);
		border *= 1.0 - inner;
		color = border + fill * (1.0 - border.a);
	}
	return color * outer;
}

fragment float4 clear_fragment() {
	return float4(0.0);
}
`
