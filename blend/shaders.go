package blend

// Fullscreen triangle without vertex buffers.
const vertexShader = `#version 330 core
void main() {
	vec2 p = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
	gl_Position = vec4(p * 2.0 - 1.0, 0.0, 1.0);
}
`

// Pass 1: look up the weight of every pixel's segment.
const maskShader = `#version 330 core
uniform isampler2D uLabels;
uniform sampler2D uLut;
uniform int uLutW;
out float oMask;
void main() {
	int l = texelFetch(uLabels, ivec2(gl_FragCoord.xy), 0).r;
	oMask = texelFetch(uLut, ivec2(l % uLutW, l / uLutW), 0).r;
}
`

// Pass 2+3: separable gaussian blur of the mask (radius = 2 sigma).
const blurShader = `#version 330 core
uniform sampler2D uSrc;
uniform ivec2 uDir;
uniform int uRadius;
uniform float uSigma;
uniform bool uWrap;
out float oMask;
void main() {
	ivec2 size = textureSize(uSrc, 0);
	ivec2 p = ivec2(gl_FragCoord.xy);
	float sum = 0.0, wsum = 0.0;
	for (int i = -uRadius; i <= uRadius; i++) {
		ivec2 q = p + uDir * i;
		if (uWrap) {
			q = (q % size + size) % size;
		} else {
			q = clamp(q, ivec2(0), size - 1);
		}
		float w = exp(-float(i * i) / (2.0 * uSigma * uSigma));
		sum += w * texelFetch(uSrc, q, 0).r;
		wsum += w;
	}
	oMask = sum / wsum;
}
`

// Pass 4: blend both texture sets with the soft mask, optionally letting
// the height maps decide which surface wins inside the transition.
const blendShader = `#version 330 core
uniform sampler2D uMask;
uniform sampler2D uA0, uA1, uA2, uA3, uA4, uA5; // albedo, roughness, normal, metallic, height, ao
uniform sampler2D uB0, uB1, uB2, uB3, uB4, uB5;
uniform vec2 uSize;
uniform float uDepth;
uniform sampler2D uShadow;      // blurred coverage of the top set
uniform float uShadowStrength;  // 0 = no shadow
uniform ivec2 uShadowOffset;    // pixels, image space (+y = down)
uniform bool uWrap;

layout(location = 0) out vec4 oAlbedo;
layout(location = 1) out vec4 oRoughness;
layout(location = 2) out vec4 oNormal;
layout(location = 3) out vec4 oMetallic;
layout(location = 4) out vec4 oHeight;
layout(location = 5) out vec4 oAO;
layout(location = 6) out vec4 oMask;

float heightWeight(float m, float hA, float hB) {
	if (uDepth <= 0.0 || m <= 0.0 || m >= 1.0) return m;
	float a = hA + (1.0 - m);
	float b = hB + m;
	float ma = max(a, b) - uDepth;
	float wa = max(a - ma, 0.0);
	float wb = max(b - ma, 0.0);
	return wb / (wa + wb);
}

void main() {
	vec2 uv = gl_FragCoord.xy / uSize;
	float m = texelFetch(uMask, ivec2(gl_FragCoord.xy), 0).r;
	float hA = texture(uA4, uv).r;
	float hB = texture(uB4, uv).r;
	float t = heightWeight(m, hA, hB);

	oAlbedo = mix(texture(uA0, uv), texture(uB0, uv), t);
	float r = mix(texture(uA1, uv).r, texture(uB1, uv).r, t);
	float mt = mix(texture(uA3, uv).r, texture(uB3, uv).r, t);
	float h = mix(hA, hB, t);
	vec3 nA = texture(uA2, uv).rgb * 2.0 - 1.0;
	vec3 nB = texture(uB2, uv).rgb * 2.0 - 1.0;
	vec3 n = mix(nA, nB, t);
	n = length(n) < 1e-6 ? vec3(0.0, 0.0, 1.0) : normalize(n);

	// ambient occlusion, darkened where the top set shadows the bottom set
	float ao = mix(texture(uA5, uv).r, texture(uB5, uv).r, t);
	if (uShadowStrength > 0.0) {
		ivec2 size = textureSize(uShadow, 0);
		ivec2 q = ivec2(gl_FragCoord.xy) - uShadowOffset;
		q = uWrap ? (q % size + size) % size : clamp(q, ivec2(0), size - 1);
		float s = texelFetch(uShadow, q, 0).r;
		ao *= 1.0 - uShadowStrength * s * (1.0 - t);
	}
	oAO = vec4(vec3(ao), 1.0);

	oRoughness = vec4(vec3(r), 1.0);
	oNormal = vec4(n * 0.5 + 0.5, 1.0);
	oMetallic = vec4(vec3(mt), 1.0);
	oHeight = vec4(vec3(h), 1.0);
	oMask = vec4(vec3(t), 1.0);
}
`
