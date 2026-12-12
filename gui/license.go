//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/license"
)

// licenseCheckEvery is how often the app asks the license server whether its
// license still holds, so a suspended or revoked one stops it soon.
const licenseCheckEvery = time.Hour

// newLicense returns the build's license manager. One that can't be set up
// is one without a server, which never activates.
func newLicense() *license.Manager {
	m, err := license.Default(version)
	if err != nil {
		return license.New(license.Options{})
	}
	return m
}

// licenseStatus is what the window shows about the license. Only tests make
// a Service without a license manager; it reports a working license there.
func (s *Service) licenseStatus() license.Status {
	if s.license == nil {
		return license.Status{Configured: true, Active: true}
	}
	return s.license.Status()
}

// LicenseStatus says whether the app is activated, and with what.
func (s *Service) LicenseStatus() license.Status { return s.licenseStatus() }

// ActivateLicense activates this computer with key.
func (s *Service) ActivateLicense(key string) (license.Status, error) {
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	st, err := s.license.Activate(ctx, key)
	s.dirty.Store(true)
	if err != nil {
		return st, err
	}
	s.logLine(app.LevelInfo, "The app is activated")
	return st, nil
}

// RefreshLicense asks the license server about the license now.
func (s *Service) RefreshLicense() (license.Status, error) {
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	st, err := s.license.Refresh(ctx)
	s.dirty.Store(true)
	return st, err
}

// DeactivateLicense frees this computer's place on the license, so the key
// can be used on another one. Nothing may be downloading.
func (s *Service) DeactivateLicense() error {
	if s.queue.Busy() {
		return errors.New("stop the downloads first")
	}
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	err := s.license.Deactivate(ctx)
	s.dirty.Store(true)
	if err == nil {
		s.logLine(app.LevelInfo, "This computer was deactivated")
	}
	return err
}

// requireLicense fails unless the app may be used now.
func (s *Service) requireLicense(ctx context.Context) error {
	if s.license == nil {
		return nil
	}
	if err := s.license.Require(ctx); err != nil {
		s.dirty.Store(true)
		return fmt.Errorf("license: %w", err)
	}
	return nil
}

// consumeLicense has the server count a class' download, and fails when the
// license doesn't allow another.
func (s *Service) consumeLicense(ctx context.Context, classID int) error {
	if s.license == nil {
		return nil
	}
	c, err := s.license.Consume(ctx, fmt.Sprintf("class:%d", classID))
	s.dirty.Store(true)
	if err != nil {
		var se *license.ServerError
		if errors.As(err, &se) && se.Code == "quota_exceeded" && se.Quota != nil && se.Quota.ResetsAt != nil {
			when := time.UnixMilli(*se.Quota.ResetsAt).Local().Format("Mon 2 Jan 15:04")
			return fmt.Errorf("%s More can be downloaded from %s.", se.Message, when)
		}
		return fmt.Errorf("license: %w", err)
	}
	if q := c.Quota; q.Limit != nil && c.Counted {
		s.logLine(app.LevelInfo, fmt.Sprintf("License: %d of %d downloads used", q.Used, *q.Limit))
	}
	return nil
}

// keepLicense checks the license with the server when the app starts and
// every hour after, so the token stays fresh and a revoked license stops the
// app. Not reaching the server is no news: the token holds for a while.
func (s *Service) keepLicense(stop <-chan struct{}) {
	if s.license == nil || !s.license.Status().Configured {
		return
	}
	wait := 2 * time.Second
	for {
		select {
		case <-stop:
			return
		case <-time.After(wait):
		}
		wait = licenseCheckEvery
		if s.license.Status().Key == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		if _, err := s.license.Refresh(ctx); err != nil {
			var se *license.ServerError
			if errors.As(err, &se) && se.IsFinal() {
				s.logLine(app.LevelWarn, "The license server refused the license: "+se.Message)
			} else {
				s.logLine(app.LevelDebug, "Could not check the license: "+err.Error())
			}
		}
		cancel()
		s.dirty.Store(true)
	}
}
