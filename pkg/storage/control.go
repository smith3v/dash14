package storage

import "github.com/smith3v/dash14/pkg/game"

// ControlState projects the transaction's current records into the rule engine.
func (m *Game) ControlState(set *GameSet) game.State {
	active := set != nil && !set.IsFinished
	state := game.State{Game: game.GameState{
		HomeTeamID: m.HomeTeamID, GuestTeamID: m.GuestTeamID,
		HomeSide: m.HomeTeamSide, GuestSide: m.GuestTeamSide,
		HomeSetsWon: m.HomeSetsWon, GuestSetsWon: m.GuestSetsWon,
		CurrentSetNumber: m.CurrentSetNumber, Status: string(m.Status),
		Phase: string(m.EffectivePhase(active)), SideSwitchedInSet5: m.SideSwitchedInSet5,
	}}
	if active {
		state.Set.SetScore = game.SetScore{
			HomeScore: set.HomeScore, GuestScore: set.GuestScore,
			SetNumber: set.SetNumber, SideSwitchedInSet5: m.SideSwitchedInSet5,
		}
	}
	return state
}

// ApplyAction persists one validated transition and its ordered history.
// The caller checks authority and freshness in the same transaction.
func (r *GameRepository) ApplyAction(m *Game, set *GameSet, a game.Action) (*GameSet, error) {
	before := m.ControlState(set)
	after, err := before.Apply(a)
	if err != nil {
		return nil, err
	}
	g := after.Game
	m.HomeTeamSide, m.GuestTeamSide = g.HomeSide, g.GuestSide
	m.HomeSetsWon, m.GuestSetsWon = g.HomeSetsWon, g.GuestSetsWon
	m.CurrentSetNumber = g.CurrentSetNumber
	m.Status = GameStatus(g.Status)
	m.SideSwitchedInSet5 = g.SideSwitchedInSet5
	m.Revision++
	if a == game.FinishMatch {
		m.RemoteControl = RemoteControl{}
	}
	if err = r.SaveGame(m); err != nil {
		return nil, err
	}
	event := GameEvent{GameID: m.ID, HomeSide: m.HomeTeamSide}
	switch a {
	case game.FinishMatch:
		event.Kind = GameEventGameEnd
	case game.StartMatch, game.NextSet:
		if a == game.StartMatch {
			if err := r.AppendEvent(&GameEvent{GameID: m.ID, HomeSide: m.HomeTeamSide, Kind: GameEventGameStart}); err != nil {
				return nil, err
			}
		}
		event.Kind = GameEventSetStart
		set = &GameSet{GameID: m.ID, SetNumber: after.Set.SetNumber}
		if err = r.CreateSet(set); err != nil {
			return nil, err
		}
	case game.FinishSet:
		event.Kind = GameEventSetEnd
		set.IsFinished = true
		if err = r.SaveSet(set); err != nil {
			return nil, err
		}
	case game.SwitchSides:
		event.Kind = GameEventSideSwitch
	default:
		event.Kind = GameEventPoint
		if a == game.RemoveHome || a == game.RemoveGuest {
			event.Kind = GameEventCorrection
		}
		event.Team = EventTeamHome
		if a == game.AddGuest || a == game.RemoveGuest {
			event.Team = EventTeamGuest
		}
		set.HomeScore, set.GuestScore = after.Set.HomeScore, after.Set.GuestScore
		if err = r.SaveSet(set); err != nil {
			return nil, err
		}
	}
	if set != nil {
		event.SetNumber, event.HomeScore, event.GuestScore = set.SetNumber, set.HomeScore, set.GuestScore
	}
	if err = r.AppendEvent(&event); err != nil {
		return nil, err
	}
	if !before.Game.SideSwitchedInSet5 && g.SideSwitchedInSet5 {
		err = r.AppendEvent(&GameEvent{
			GameID: m.ID, Kind: GameEventSideSwitch, HomeSide: g.HomeSide,
			SetNumber: event.SetNumber, HomeScore: event.HomeScore, GuestScore: event.GuestScore,
		})
	}
	if a == game.FinishSet {
		return nil, err
	}
	return set, err
}
