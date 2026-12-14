package irmetrics

import "math"

// Within reports whether the interval lies strictly inside ±margin, the TOST
// condition for calling a mean difference equivalent to zero.
func (i Interval) Within(margin float64) bool {
	return -margin < i.Low && i.High < margin
}

// PairedTInterval is the mean of differences with its two-sided Student t
// interval at confidence, as a paired t-test computes it. ok is false for
// fewer than two differences, which have no spread.
func PairedTInterval(differences []float64, confidence float64) (interval Interval, ok bool) {
	n := len(differences)
	if n < 2 {
		return Interval{}, false
	}
	m := mean(differences)
	halfWidth := studentTQuantile(1-(1-confidence)/2, float64(n-1)) * standardError(differences, m)
	return Interval{Mean: m, Low: m - halfWidth, High: m + halfWidth}, true
}

// Design is the error rates a paired test is planned for.
type Design struct {
	// Alpha is the two-sided false-alarm rate.
	Alpha float64
	// Power is the chance of detecting a true gap of the size asked for.
	Power float64
}

// MinimumDetectableGap is the smallest true mean difference a two-sided paired
// t-test over these queries detects at design: (t(1-α/2, n-1) + t(power, n-1))
// · sd / √n. ok is false for fewer than two differences.
func MinimumDetectableGap(differences []float64, design Design) (gap float64, ok bool) {
	n := len(differences)
	if n < 2 {
		return 0, false
	}
	df := float64(n - 1)
	quantiles := studentTQuantile(1-design.Alpha/2, df) + studentTQuantile(design.Power, df)
	return quantiles * standardError(differences, mean(differences)), true
}

func standardError(values []float64, mean float64) float64 {
	var squares float64
	for _, v := range values {
		squares += (v - mean) * (v - mean)
	}
	n := float64(len(values))
	return math.Sqrt(squares/(n-1)) / math.Sqrt(n)
}

// studentTQuantile inverts studentTCDF by bisection, to float precision.
func studentTQuantile(p, df float64) float64 {
	low, high := -1.0, 1.0
	for studentTCDF(low, df) > p {
		low *= 2
	}
	for studentTCDF(high, df) < p {
		high *= 2
	}
	for range 200 {
		middle := (low + high) / 2
		if middle == low || middle == high {
			break
		}
		if studentTCDF(middle, df) < p {
			low = middle
		} else {
			high = middle
		}
	}
	return (low + high) / 2
}

// studentTCDF is P(T ≤ t) for Student's t with df degrees of freedom, through
// the regularized incomplete beta function.
func studentTCDF(t, df float64) float64 {
	tail := 0.5 * regularizedIncompleteBeta(df/2, 0.5, df/(df+t*t))
	if t > 0 {
		return 1 - tail
	}
	return tail
}

// regularizedIncompleteBeta is I_x(a, b), from its continued fraction on
// whichever side of the mean converges fast (Numerical Recipes §6.4).
func regularizedIncompleteBeta(a, b, x float64) float64 {
	switch {
	case x <= 0:
		return 0
	case x >= 1:
		return 1
	}
	lgammaSum, _ := math.Lgamma(a + b)
	lgammaA, _ := math.Lgamma(a)
	lgammaB, _ := math.Lgamma(b)
	front := math.Exp(lgammaSum - lgammaA - lgammaB + a*math.Log(x) + b*math.Log(1-x))
	if x < (a+1)/(a+b+2) {
		return front * betaContinuedFraction(a, b, x) / a
	}
	return 1 - front*betaContinuedFraction(b, a, 1-x)/b
}

// betaContinuedFraction evaluates the incomplete beta continued fraction by
// the modified Lentz method.
func betaContinuedFraction(a, b, x float64) float64 {
	const (
		tiny      = 1e-300
		precision = 1e-16
	)
	nonZero := func(v float64) float64 {
		if math.Abs(v) < tiny {
			return tiny
		}
		return v
	}
	c := 1.0
	d := 1 / nonZero(1-(a+b)*x/(a+1))
	fraction := d
	for m := 1.0; m <= 1000; m++ {
		even := m * (b - m) * x / ((a + 2*m - 1) * (a + 2*m))
		d = 1 / nonZero(1+even*d)
		c = nonZero(1 + even/c)
		fraction *= d * c

		odd := -(a + m) * (a + b + m) * x / ((a + 2*m) * (a + 2*m + 1))
		d = 1 / nonZero(1+odd*d)
		c = nonZero(1 + odd/c)
		step := d * c
		fraction *= step
		if math.Abs(step-1) < precision {
			break
		}
	}
	return fraction
}
