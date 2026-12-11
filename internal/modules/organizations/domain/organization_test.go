package domain

import (
	"errors"
	"math"
	"testing"
)

func TestBrandingHexValidationAndWCAGContrast(t *testing.T) {
	validColors := []string{"#4F46E5", "#000000", "#FFFFFF", "#a1b2c3"}
	for _, c := range validColors {
		if err := ValidateHexColor(c); err != nil {
			t.Errorf("ValidateHexColor(%q) unexpected error: %v", c, err)
		}
	}

	invalidColors := []string{"", "4F46E5", "#FFF", "#12345G", "#1234567", "rgb(0,0,0)", "red"}
	for _, c := range invalidColors {
		if err := ValidateHexColor(c); !errors.Is(err, ErrInvalidBranding) {
			t.Errorf("ValidateHexColor(%q) = %v, want ErrInvalidBranding", c, err)
		}
	}

	// Black on white must be 21:1
	ratio, err := ContrastRatio("#000000", "#FFFFFF")
	if err != nil {
		t.Fatalf("ContrastRatio error: %v", err)
	}
	if math.Abs(ratio-21.0) > 0.01 {
		t.Fatalf("ContrastRatio(#000000, #FFFFFF) = %.2f, want 21.00", ratio)
	}

	// Tevvit Indigo #4F46E5 on #FFFFFF meets WCAG AA (>= 4.5:1)
	ok, err := MeetsWCAGAA("#FFFFFF", "#4F46E5")
	if err != nil || !ok {
		t.Fatalf("expected #FFFFFF on #4F46E5 to meet WCAG AA, ok=%v err=%v", ok, err)
	}

	// Very similar light grays fail WCAG AA
	lowOK, err := MeetsWCAGAA("#EEEEEE", "#FFFFFF")
	if err != nil || lowOK {
		t.Fatalf("expected #EEEEEE on #FFFFFF to fail WCAG AA, ok=%v err=%v", lowOK, err)
	}

	// RecommendedForeground picks white for dark indigo and dark slate for bright yellow
	fgDark, err := RecommendedForeground("#4F46E5")
	if err != nil || fgDark != "#FFFFFF" {
		t.Fatalf("RecommendedForeground(#4F46E5) = %q, err=%v; want #FFFFFF", fgDark, err)
	}
	fgLight, err := RecommendedForeground("#FACC15")
	if err != nil || fgLight != "#0F172A" {
		t.Fatalf("RecommendedForeground(#FACC15) = %q, err=%v; want #0F172A", fgLight, err)
	}

	// XSS javascript: logo_url must be rejected
	badBranding := Branding{
		PrimaryColor:    "#4F46E5",
		SecondaryColor:  "#818CF8",
		LogoURL:         "javascript:alert(1)",
		BrandingVersion: 1,
	}
	if err := badBranding.Validate(); !errors.Is(err, ErrInvalidBranding) {
		t.Fatalf("expected ErrInvalidBranding for javascript: logo_url, got %v", err)
	}
}
