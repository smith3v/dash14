package game

// IncrementHome adds one point to the home team score and returns the updated
// ScoreResult.
func IncrementHome(s SetScore) ScoreResult {
	s.HomeScore++
	return buildResult(s)
}

// DecrementHome subtracts one point from the home team score. The score will
// not go below zero.
func DecrementHome(s SetScore) ScoreResult {
	if s.HomeScore > 0 {
		s.HomeScore--
	}
	return buildResult(s)
}

// IncrementGuest adds one point to the guest team score and returns the
// updated ScoreResult.
func IncrementGuest(s SetScore) ScoreResult {
	s.GuestScore++
	return buildResult(s)
}

// DecrementGuest subtracts one point from the guest team score. The score
// will not go below zero.
func DecrementGuest(s SetScore) ScoreResult {
	if s.GuestScore > 0 {
		s.GuestScore--
	}
	return buildResult(s)
}

// buildResult assembles a ScoreResult from the current SetScore.
//
// For set 5, SideSwitch is set to true the first time either team reaches
// 8 points. Once s.SideSwitchedInSet5 is already true, SideSwitch will not
// fire again. When a side switch is emitted the returned Set carries
// SideSwitchedInSet5=true so the caller can persist the updated state.
func buildResult(s SetScore) ScoreResult {
	sideSwitch := false
	if s.SetNumber == 5 && !s.SideSwitchedInSet5 && (s.HomeScore >= 8 || s.GuestScore >= 8) {
		sideSwitch = true
		s.SideSwitchedInSet5 = true
	}
	return ScoreResult{
		Set:        s,
		Finishable: isFinishable(s),
		SideSwitch: sideSwitch,
	}
}

func (s SetScore) target() int {
	if s.SetNumber == 5 {
		return 15
	}
	return 25
}

// Beyond deuce, a set stops at exactly two points of separation.
// A correction must not create an unreachable result such as 26–23.
func (s SetScore) canRemove(own, other int) bool {
	return own > 0 && (other <= s.target() || other-own < 2)
}

func isFinishable(s SetScore) bool {
	lead, trail := max(s.HomeScore, s.GuestScore), min(s.HomeScore, s.GuestScore)
	return lead >= s.target() && lead-trail >= 2
}
