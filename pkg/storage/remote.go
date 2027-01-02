package storage

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

// RemoteControl lives on the game so a handover and the score always share
// one snapshot. Session is an identifier, never a bearer credential.
type RemoteControl struct {
	RemoteDeviceID          uint `gorm:"not null;default:0"`
	RemoteSession           string
	RemoteName              string
	RemoteContact           time.Time
	RemoteBattery           *int
	RemoteDisconnectPending bool
}

type RemoteDevice struct {
	ID       uint
	Name     string
	Owner    int64
	Version  int64
	Verifier string `gorm:"uniqueIndex" json:"-"`
}

// Claim IDs remain reserved after release to prevent delayed requests from
// silently taking back control.
type RemoteClaim struct {
	DeviceID uint   `gorm:"primaryKey;autoIncrement:false"`
	GameID   uint   `gorm:"primaryKey;autoIncrement:false"`
	ClaimID  string `gorm:"primaryKey"`
	Session  string
}

type RemoteReceipt struct {
	DeviceID  uint   `gorm:"primaryKey;autoIncrement:false"`
	GameID    uint   `gorm:"primaryKey;autoIncrement:false"`
	Session   string `gorm:"primaryKey"`
	EventID   string `gorm:"primaryKey"`
	Request   string
	Response  []byte
	CreatedAt time.Time
}

func (r *GameRepository) PairDevice(d *RemoteDevice) error {
	if err := r.RequireAdminVersion(d.Owner, d.Version); err != nil {
		return err
	}
	return r.db.Create(d).Error
}

func (r *GameRepository) RemoteDevices(owner, version int64) ([]RemoteDevice, error) {
	var devices []RemoteDevice
	err := r.db.Where("owner = ? AND version = ?", owner, version).Order("id").Find(&devices).Error
	return devices, err
}

func (r *GameRepository) AuthenticateRemote(verifier string) (RemoteDevice, error) {
	var d RemoteDevice
	err := r.db.Where("verifier = ?", verifier).Take(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return d, ErrAdminUnauthorized
	}
	if err != nil {
		return d, err
	}
	return d, r.RequireAdminVersion(d.Owner, d.Version)
}

func (r *GameRepository) UnpairDevice(owner int64, id uint) error {
	result := r.db.Where("owner = ? AND id = ?", owner, id).Delete(&RemoteDevice{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return clearRemote(r.db.Model(&Game{}).Where("remote_device_id = ?", id))
}

func clearRemote(query *gorm.DB) error {
	return query.Select("RemoteDeviceID", "RemoteSession", "RemoteName", "RemoteContact", "RemoteBattery", "RemoteDisconnectPending").Updates(&Game{}).Error
}

func (r *GameRepository) FindClaim(c *RemoteClaim) error {
	return r.db.Take(c).Error
}
func (r *GameRepository) CreateClaim(c *RemoteClaim) error         { return r.db.Create(c).Error }
func (r *GameRepository) FindReceipt(receipt *RemoteReceipt) error { return r.db.Take(receipt).Error }
func (r *GameRepository) CreateReceipt(receipt *RemoteReceipt) error {
	return r.db.Create(receipt).Error
}
