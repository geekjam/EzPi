package tui

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// This file ports pi's color pipeline (pi-tui's parseColor/okhsl/oklch) so
// that theme files written for pi resolve to the same RGB values. The formulas
// are Björn Ottosson's OKLab/OKHSL reference implementation; pi's exact
// constants are kept for byte-for-byte color parity.

type rgb struct{ r, g, b uint8 }

var (
	linearSRGBToLMS = [3][3]float64{
		{0.4122214694707629, 0.5363325372617349, 0.0514459932675022},
		{0.2119034958178251, 0.6806995506452344, 0.1073969535369405},
		{0.0883024591900564, 0.2817188391361215, 0.6299787016738222},
	}
	lmsToLab = [3][3]float64{
		{0.210454268309314, 0.793617774702305, -0.0040720430116193},
		{1.9779985324311684, -2.42859224204858, 0.450593709617411},
		{0.0259040424655478, 0.7827717124575296, -0.8086757549230774},
	}
	labToLMS = [3][3]float64{
		{1, 0.3963377773761749, 0.2158037573099136},
		{1, -0.1055613458156586, -0.0638541728258133},
		{1, -0.0894841775298119, -1.2914855480194092},
	}
	lmsToLinearSRGB = [3][3]float64{
		{4.076741636075958, -3.307711539258063, 0.2309699031821043},
		{-1.2684379732850315, 2.609757349287688, -0.341319376002657},
		{-0.0041960761386756, -0.7034186179359362, 1.7076146940746117},
	}
	saturationFit = [3]struct {
		seed    [2]float64
		coeffs  [5]float64
		weights [3]float64
	}{
		{[2]float64{-1.8817031, -0.80936501}, [5]float64{1.19086277, 1.76576728, 0.59662641, 0.75515197, 0.56771245}, lmsToLinearSRGB[0]},
		{[2]float64{1.8144408, -1.19445267}, [5]float64{0.73956515, -0.45954404, 0.08285427, 0.12541073, -0.14503204}, lmsToLinearSRGB[1]},
		{[2]float64{0.13110758, 1.81333971}, [5]float64{1.35733652, -0.00915799, -1.1513021, -0.50559606, 0.00692167}, lmsToLinearSRGB[2]},
	}
)

const (
	colorK1 = 0.206
	colorK2 = 0.03
	colorK3 = (1 + colorK1) / (1 + colorK2)
)

func multiply3(m [3][3]float64, v [3]float64) [3]float64 {
	return [3]float64{
		m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2],
	}
}

func linearToSRGB(value float64) float64 {
	if value > 0.0031308 {
		return 1.055*math.Pow(value, 1/2.4) - 0.055
	}
	return 12.92 * value
}

func srgbToLinear(value float64) float64 {
	if value <= 0.04045 {
		return value / 12.92
	}
	return math.Pow((value+0.055)/1.055, 2.4)
}

func oklabToLinearSRGB(lab [3]float64) [3]float64 {
	lms := multiply3(labToLMS, lab)
	for i := range lms {
		lms[i] = lms[i] * lms[i] * lms[i]
	}
	return multiply3(lmsToLinearSRGB, lms)
}

func linearSRGBToOklab(rgbv [3]float64) [3]float64 {
	lms := multiply3(linearSRGBToLMS, rgbv)
	for i := range lms {
		lms[i] = math.Cbrt(lms[i])
	}
	return multiply3(lmsToLab, lms)
}

func rgbToOklab(c rgb) [3]float64 {
	return linearSRGBToOklab([3]float64{
		srgbToLinear(float64(c.r) / 255),
		srgbToLinear(float64(c.g) / 255),
		srgbToLinear(float64(c.b) / 255),
	})
}

func linearSRGBToRGB(linear [3]float64) rgb {
	var out rgb
	channels := []*uint8{&out.r, &out.g, &out.b}
	for i, value := range linear {
		v := math.Min(1, math.Max(0, linearToSRGB(value)))
		*channels[i] = uint8(math.Round(v * 255))
	}
	return out
}

func oklabToOkhslLightness(x float64) float64 {
	d := colorK3*x - colorK1
	return 0.5 * (d + math.Sqrt(d*d+4*colorK2*colorK3*x))
}

func okhslToOklabLightness(x float64) float64 {
	return (x*x + colorK1*x) / (colorK3 * (x + colorK2))
}

func lmsSlopes(a, b float64) [3]float64 {
	return [3]float64{
		labToLMS[0][1]*a + labToLMS[0][2]*b,
		labToLMS[1][1]*a + labToLMS[1][2]*b,
		labToLMS[2][1]*a + labToLMS[2][2]*b,
	}
}

func maxSaturation(a, b float64) float64 {
	channel := 2
	for i := 0; i < 2; i++ {
		if saturationFit[i].seed[0]*a+saturationFit[i].seed[1]*b > 1 {
			channel = i
			break
		}
	}
	fit := saturationFit[channel]
	k0, k1, k2, k3, k4 := fit.coeffs[0], fit.coeffs[1], fit.coeffs[2], fit.coeffs[3], fit.coeffs[4]
	saturation := k0 + k1*a + k2*b + k3*a*a + k4*a*b
	slopes := lmsSlopes(a, b)
	var base [3]float64
	for i := range base {
		base[i] = 1 + saturation*slopes[i]
	}
	dot := func(values [3]float64) float64 {
		return fit.weights[0]*values[0] + fit.weights[1]*values[1] + fit.weights[2]*values[2]
	}
	var cubes, first, second [3]float64
	for i := range cubes {
		cubes[i] = base[i] * base[i] * base[i]
		first[i] = 3 * slopes[i] * base[i] * base[i]
		second[i] = 6 * slopes[i] * slopes[i] * base[i]
	}
	f2 := dot(cubes)
	f1 := dot(first)
	f22 := dot(second)
	return saturation - f2*f1/(f1*f1-0.5*f2*f22)
}

func cusp(a, b float64) (lightness, chroma float64) {
	saturation := maxSaturation(a, b)
	linear := oklabToLinearSRGB([3]float64{1, saturation * a, saturation * b})
	lightness = math.Cbrt(1 / math.Max(linear[0], math.Max(linear[1], linear[2])))
	return lightness, lightness * saturation
}

func maxChroma(a, b, lightness, cuspL, cuspC float64) float64 {
	if lightness <= cuspL {
		return cuspC * lightness / cuspL
	}
	t := cuspC * (lightness - 1) / (cuspL - 1)
	slopes := lmsSlopes(a, b)
	var cubes, first, second [3]float64
	for i := range cubes {
		lms := lightness + t*slopes[i]
		cubes[i] = lms * lms * lms
		first[i] = 3 * slopes[i] * lms * lms
		second[i] = 6 * slopes[i] * slopes[i] * lms
	}
	dot := func(row [3]float64, values [3]float64) float64 {
		return row[0]*values[0] + row[1]*values[1] + row[2]*values[2]
	}
	minStep := math.MaxFloat64
	for _, row := range lmsToLinearSRGB {
		f2 := dot(row, cubes) - 1
		f1 := dot(row, first)
		f22 := dot(row, second)
		u := f1 / (f1*f1 - 0.5*f2*f22)
		if u >= 0 {
			if candidate := -f2 * u; candidate < minStep {
				minStep = candidate
			}
		}
	}
	return t + minStep
}

func chromaStops(lightness, a, b float64) (c0, cMid, cMax float64) {
	cuspL, cuspC := cusp(a, b)
	cMax = maxChroma(a, b, lightness, cuspL, cuspC)
	k := cMax / math.Min(lightness*(cuspC/cuspL), (1-lightness)*(cuspC/(1-cuspL)))
	midS := 0.11516993 + 1/(7.4477897+4.1590124*b+a*(-2.19557347+1.75198401*b+a*(-2.13704948-10.02301043*b+a*(-4.24894561+5.38770819*b+4.69891013*a))))
	midT := 0.11239642 + 1/(1.6132032-0.68124379*b+a*(0.40370612+0.90148123*b+a*(-0.27087943+0.6122399*b+a*(0.00299215-0.45399568*b-0.14661872*a))))
	cMid = 0.9 * k * math.Sqrt(math.Sqrt(1/(1/math.Pow(lightness*midS, 4)+1/math.Pow((1-lightness)*midT, 4))))
	c0 = math.Sqrt(1 / (1/math.Pow(lightness*0.4, 2) + 1/math.Pow((1-lightness)*0.8, 2)))
	return c0, cMid, cMax
}

func okhslToRGB(hue, saturation, lightness float64) rgb {
	L := okhslToOklabLightness(lightness)
	lab := [3]float64{L, 0, 0}
	if L > 0 && L < 1 && saturation > 0 {
		angle := 2 * math.Pi * math.Mod(math.Mod(hue, 360)+360, 360) / 360
		a, b := math.Cos(angle), math.Sin(angle)
		c0, cMid, cMax := chromaStops(L, a, b)
		var chroma float64
		if saturation < 0.8 {
			t := 1.25 * saturation
			k := 0.8 * c0
			chroma = t * k / (1 - (1-k/cMid)*t)
		} else {
			t := 5 * (saturation - 0.8)
			k := 0.2 * cMid * cMid * 1.25 * 1.25 / c0
			chroma = cMid + t*k/(1-(1-k/(cMax-cMid))*t)
		}
		lab = [3]float64{L, chroma * a, chroma * b}
	}
	return linearSRGBToRGB(oklabToLinearSRGB(lab))
}

func oklchToRGB(lightness, chroma, hue float64) rgb {
	radians := hue * math.Pi / 180
	cosine, sine := math.Cos(radians), math.Sin(radians)
	atChroma := func(c float64) [3]float64 {
		return oklabToLinearSRGB([3]float64{lightness, c * cosine, c * sine})
	}
	direct := atChroma(chroma)
	if inSRGBGamut(direct) {
		return linearSRGBToRGB(direct)
	}
	linear := atChroma(0)
	low, high := 0.0, chroma
	for i := 0; i < 20; i++ {
		mid := (low + high) / 2
		candidate := atChroma(mid)
		if inSRGBGamut(candidate) {
			low = mid
			linear = candidate
		} else {
			high = mid
		}
	}
	return linearSRGBToRGB(linear)
}

func inSRGBGamut(linear [3]float64) bool {
	for _, channel := range linear {
		if channel < -1e-7 || channel > 1+1e-7 {
			return false
		}
	}
	return true
}

// parseThemeColor parses one theme color value: hex, 0-255 palette index,
// okhsl()/oklch(), or "" for the terminal default. The returned string is a
// lipgloss color spec; "" means no color of its own.
func parseThemeColor(value any) (string, error) {
	switch v := value.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return "", nil
		}
		if strings.HasPrefix(trimmed, "#") {
			digits := strings.TrimPrefix(trimmed, "#")
			if !validHexColor(digits) {
				return "", fmt.Errorf("invalid hex color %q", v)
			}
			if len(digits) == 3 {
				digits = string([]byte{digits[0], digits[0], digits[1], digits[1], digits[2], digits[2]})
			}
			return "#" + strings.ToLower(digits), nil
		}
		if c, ok := parseOKHSL(trimmed); ok {
			return c, nil
		}
		if c, ok := parseOKLCH(trimmed); ok {
			return c, nil
		}
		return "", fmt.Errorf("invalid color %q", v)
	case float64:
		if v != math.Trunc(v) || v < 0 || v > 255 {
			return "", fmt.Errorf("ANSI color index must be 0-255, got %v", v)
		}
		return strconv.Itoa(int(v)), nil
	case int:
		if v < 0 || v > 255 {
			return "", fmt.Errorf("ANSI color index must be 0-255, got %d", v)
		}
		return strconv.Itoa(v), nil
	default:
		return "", fmt.Errorf("unsupported color value %T", value)
	}
}

func validHexColor(digits string) bool {
	if len(digits) != 3 && len(digits) != 6 {
		return false
	}
	for _, r := range digits {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

var numberPattern = `[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?`

var (
	okhslPattern = regexp.MustCompile(`(?i)^okhsl\(\s*(` + numberPattern + `)(?:deg)?\s+(` + numberPattern + `)(%)?\s+(` + numberPattern + `)(%)?\s*\)$`)
	oklchPattern = regexp.MustCompile(`(?i)^oklch\(\s*(` + numberPattern + `)(%)?\s+(` + numberPattern + `)\s+(` + numberPattern + `)(?:deg)?\s*\)$`)
)

func parseOKHSL(value string) (string, bool) {
	matches := okhslPattern.FindStringSubmatch(value)
	if matches == nil {
		return "", false
	}
	hue := parseFloat(matches[1])
	saturation := parseFloat(matches[2])
	if matches[3] != "" {
		saturation /= 100
	}
	lightness := parseFloat(matches[4])
	if matches[5] != "" {
		lightness /= 100
	}
	if saturation < 0 || saturation > 1 || lightness < 0 || lightness > 1 {
		return "", false
	}
	c := okhslToRGB(hue, saturation, lightness)
	return hexString(c), true
}

func parseOKLCH(value string) (string, bool) {
	matches := oklchPattern.FindStringSubmatch(value)
	if matches == nil {
		return "", false
	}
	lightness := parseFloat(matches[1])
	if matches[2] != "" {
		lightness /= 100
	}
	chroma := parseFloat(matches[3])
	hue := parseFloat(matches[4])
	if lightness < 0 || lightness > 1 || chroma < 0 {
		return "", false
	}
	c := oklchToRGB(lightness, chroma, hue)
	return hexString(c), true
}

func hexString(c rgb) string {
	return fmt.Sprintf("#%02x%02x%02x", c.r, c.g, c.b)
}

func parseFloat(s string) float64 {
	value, _ := strconv.ParseFloat(s, 64)
	return value
}
