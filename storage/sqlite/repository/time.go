package repository

import "time"

func inLocation(value time.Time, location *time.Location) time.Time {
	if value.IsZero() {
		return value
	}
	return value.In(location)
}
