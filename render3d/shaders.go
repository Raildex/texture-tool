package render3d

const meshVS = `#version 330 core
layout(location = 0) in vec3 aPos;
layout(location = 1) in vec3 aNormal;
layout(location = 2) in vec3 aTangent;
layout(location = 3) in vec2 aUV;
uniform mat4 uViewProj;
out vec3 vPos;
out vec3 vNormal;
out vec3 vTangent;
out vec2 vUV;
void main() {
	vPos = aPos;
	vNormal = aNormal;
	vTangent = aTangent;
	vUV = aUV;
	gl_Position = uViewProj * vec4(aPos, 1.0);
}
`

// shared helpers: equirect lookup with rotation, tone mapping
const commonGLSL = `
const float PI = 3.14159265359;
uniform float uEnvRot;
uniform float uExposure;

vec2 dirToUV(vec3 d) {
	float c = cos(-uEnvRot), s = sin(-uEnvRot);
	d = vec3(c * d.x + s * d.z, d.y, -s * d.x + c * d.z);
	float phi = atan(d.x, -d.z);
	float theta = acos(clamp(d.y, -1.0, 1.0));
	return vec2(phi / (2.0 * PI) + 0.5, theta / PI);
}

vec3 aces(vec3 x) {
	return clamp((x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14), 0.0, 1.0);
}

vec4 finish(vec3 c) {
	c = aces(c * uExposure);
	return vec4(pow(c, vec3(1.0 / 2.2)), 1.0);
}
`

const meshFS = `#version 330 core
in vec3 vPos;
in vec3 vNormal;
in vec3 vTangent;
in vec2 vUV;
out vec4 oColor;

uniform sampler2D uAlbedo, uNormalMap, uRoughness, uMetallic, uHeight, uAO;
uniform sampler2D uEnv, uIrr;
uniform float uEnvLod;
uniform float uEnvIntensity;
uniform vec3 uSunDir;
uniform vec3 uSunColor;
uniform vec3 uCamPos;
uniform float uTiling;
uniform float uHeightScale;
uniform bool uFlipGreen;
` + commonGLSL + `

float D_GGX(float NoH, float a) {
	float a2 = a * a;
	float d = NoH * NoH * (a2 - 1.0) + 1.0;
	return a2 / (PI * d * d);
}
float G_Smith(float NoV, float NoL, float r) {
	float k = (r + 1.0) * (r + 1.0) / 8.0;
	return (NoV / (NoV * (1.0 - k) + k)) * (NoL / (NoL * (1.0 - k) + k));
}
vec3 F_Schlick(float c, vec3 F0) {
	return F0 + (1.0 - F0) * pow(1.0 - c, 5.0);
}
vec3 F_SchlickRough(float c, vec3 F0, float r) {
	return F0 + (max(vec3(1.0 - r), F0) - F0) * pow(1.0 - c, 5.0);
}
// Karis' analytical approximation of the split-sum environment BRDF
vec2 envBRDF(float r, float NoV) {
	const vec4 c0 = vec4(-1.0, -0.0275, -0.572, 0.022);
	const vec4 c1 = vec4(1.0, 0.0425, 1.04, -0.04);
	vec4 r4 = r * c0 + c1;
	float a004 = min(r4.x * r4.x, exp2(-9.28 * NoV)) * r4.x + r4.y;
	return vec2(-1.04, 1.04) * a004 + r4.zw;
}

void main() {
	vec3 Nv = normalize(vNormal);
	vec3 T = normalize(vTangent - Nv * dot(Nv, vTangent));
	vec3 B = cross(Nv, T); // "up" in the image (OpenGL normal maps)
	vec3 V = normalize(uCamPos - vPos);

	// parallax occlusion mapping (height 1 = top surface)
	vec2 uv = vUV * uTiling;
	vec2 dx = dFdx(uv), dy = dFdy(uv);
	if (uHeightScale > 0.0) {
		vec3 vt = vec3(dot(V, T), dot(V, B), dot(V, Nv));
		vec2 P = vec2(vt.x, -vt.y) / max(vt.z, 0.08) * uHeightScale;
		float layers = mix(48.0, 12.0, clamp(vt.z, 0.0, 1.0));
		float layerStep = 1.0 / layers;
		vec2 dUV = P * layerStep;
		float cur = 0.0;
		float depth = 1.0 - textureGrad(uHeight, uv, dx, dy).r;
		vec2 prevUV = uv;
		float prevDepth = depth;
		for (int i = 0; i < 64 && cur < depth; i++) {
			prevUV = uv;
			prevDepth = depth - cur;
			uv -= dUV;
			cur += layerStep;
			depth = 1.0 - textureGrad(uHeight, uv, dx, dy).r;
		}
		float after = depth - cur;
		float w = after / (after - prevDepth + 1e-5);
		uv = mix(uv, prevUV, clamp(w, 0.0, 1.0));
	}

	vec3 albedo = pow(textureGrad(uAlbedo, uv, dx, dy).rgb, vec3(2.2));
	float rough = clamp(textureGrad(uRoughness, uv, dx, dy).r, 0.03, 1.0);
	float metal = clamp(textureGrad(uMetallic, uv, dx, dy).r, 0.0, 1.0);
	float ao = textureGrad(uAO, uv, dx, dy).r;
	vec3 nm = textureGrad(uNormalMap, uv, dx, dy).rgb * 2.0 - 1.0;
	if (uFlipGreen) nm.y = -nm.y;
	vec3 N = normalize(T * nm.x + B * nm.y + Nv * max(nm.z, 0.0));
	if (dot(N, V) < 0.0) N = normalize(N + Nv * (0.01 - dot(N, V)));

	vec3 F0 = mix(vec3(0.04), albedo, metal);
	float NoV = max(dot(N, V), 1e-4);

	// sun
	vec3 L = normalize(uSunDir);
	vec3 H = normalize(L + V);
	float NoL = max(dot(N, L), 0.0);
	vec3 direct = vec3(0.0);
	if (NoL > 0.0) {
		float a = rough * rough;
		vec3 F = F_Schlick(max(dot(H, V), 0.0), F0);
		vec3 spec = D_GGX(max(dot(N, H), 0.0), a) * G_Smith(NoV, NoL, rough) * F / max(4.0 * NoV * NoL, 1e-4);
		vec3 kd = (1.0 - F) * (1.0 - metal);
		direct = (kd * albedo / PI + spec) * uSunColor * NoL;
	}

	// image based lighting
	vec3 F = F_SchlickRough(NoV, F0, rough);
	vec3 kd = (1.0 - F) * (1.0 - metal);
	vec3 diffuse = texture(uIrr, dirToUV(N)).rgb * albedo;
	vec3 R = reflect(-V, N);
	vec3 pre = textureLod(uEnv, dirToUV(R), rough * uEnvLod).rgb;
	vec2 ab = envBRDF(rough, NoV);
	vec3 ambient = (kd * diffuse + pre * (F0 * ab.x + ab.y)) * ao * uEnvIntensity;

	oColor = finish(ambient + direct);
}
`

const bgVS = `#version 330 core
out vec2 vNDC;
void main() {
	vec2 p = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2) * 2.0 - 1.0;
	vNDC = p;
	gl_Position = vec4(p, 0.9999, 1.0);
}
`

const bgFS = `#version 330 core
in vec2 vNDC;
out vec4 oColor;
uniform sampler2D uEnv;
uniform float uLod;
uniform float uEnvIntensity;
uniform vec3 uCamFwd, uCamRight, uCamUp;
uniform vec2 uTan; // tan(fov/2) * aspect, tan(fov/2)
` + commonGLSL + `
void main() {
	vec3 d = normalize(uCamFwd + vNDC.x * uTan.x * uCamRight + vNDC.y * uTan.y * uCamUp);
	oColor = finish(textureLod(uEnv, dirToUV(d), uLod).rgb * uEnvIntensity);
}
`
