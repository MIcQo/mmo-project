package world

// Alignment constants and thresholds matching Metin2 Gameforge specifications.
// Alignment runs from -20,000 to +20,000 across 9 named rank tiers.
const (
	AlignmentMin = -20000
	AlignmentMax = 20000

	RankCruelThreshold      = -12000
	RankMaliciousThreshold  = -8000
	RankFraudulentThreshold = -4000
	RankAggressiveThreshold = -1
	RankNeutralThreshold    = 0
	RankFriendlyThreshold   = 1000
	RankGoodThreshold       = 4000
	RankNobleThreshold      = 8000
	RankChivalricThreshold  = 12000
)

type RankTier int

const (
	RankCruel RankTier = iota
	RankMalicious
	RankFraudulent
	RankAggressive
	RankNeutral
	RankFriendly
	RankGood
	RankNoble
	RankChivalric
)

// RankTierOf returns the RankTier enum corresponding to the given alignment points.
// Positive tiers:
//
//	Chivalric:  12,000 .. 20,000
//	Noble:       8,000 .. 11,999
//	Good:        4,000 ..  7,999
//	Friendly:    1,000 ..  3,999
//
// Neutral tier:
//
//	Neutral:         0 ..    999
//
// Negative tiers:
//
//	Aggressive:     -1 .. -3,999
//	Fraudulent: -4,000 .. -7,999
//	Malicious:  -8,000 .. -11,999
//	Cruel:     -12,000 .. -20,000
func RankTierOf(alignment int) RankTier {
	switch {
	case alignment >= RankChivalricThreshold:
		return RankChivalric
	case alignment >= RankNobleThreshold:
		return RankNoble
	case alignment >= RankGoodThreshold:
		return RankGood
	case alignment >= RankFriendlyThreshold:
		return RankFriendly
	case alignment >= RankNeutralThreshold:
		return RankNeutral
	case alignment >= -3999:
		return RankAggressive
	case alignment >= -7999:
		return RankFraudulent
	case alignment >= -11999:
		return RankMalicious
	default:
		return RankCruel
	}
}

// RankTierName returns the display name of the rank tier for a given alignment value.
func RankTierName(alignment int) string {
	switch RankTierOf(alignment) {
	case RankChivalric:
		return "Chivalric"
	case RankNoble:
		return "Noble"
	case RankGood:
		return "Good"
	case RankFriendly:
		return "Friendly"
	case RankNeutral:
		return "Neutral"
	case RankAggressive:
		return "Aggressive"
	case RankFraudulent:
		return "Fraudulent"
	case RankMalicious:
		return "Malicious"
	case RankCruel:
		return "Cruel"
	default:
		return "Neutral"
	}
}
