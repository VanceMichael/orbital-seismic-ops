package postgres

import (
	"context"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func (q *queries) Station(ctx context.Context, id string) (domain.SensorStation, error) {
	var station domain.SensorStation
	err := q.db.QueryRow(ctx, `
SELECT id::text,site_id::text,code,status,capabilities,calibration_due,version,created_at,updated_at
FROM sensor_stations WHERE id=$1`, id).Scan(&station.ID, &station.SiteID, &station.Code, &station.Status,
		&station.Capabilities, &station.CalibrationDue, &station.Version, &station.CreatedAt, &station.UpdatedAt)
	return station, mapError(err)
}

func (q *queries) InsertCalibration(ctx context.Context, run domain.CalibrationRun) error {
	tag, err := q.db.Exec(ctx, `
UPDATE sensor_stations SET status='calibrating',version=version+1,updated_at=now()
WHERE id=$1 AND version=$2 AND status IN ('offline','ready')`, run.StationID, run.StationVersion)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	_, err = q.db.Exec(ctx, `
INSERT INTO calibration_runs(id,station_id,station_version,status,started_at,finished_at,report,created_by,created_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, run.ID, run.StationID, run.StationVersion, run.Status, run.StartedAt,
		run.FinishedAt, run.Report, run.CreatedBy, run.CreatedAt)
	return mapError(err)
}

func (q *queries) CalibrationRun(ctx context.Context, id string) (domain.CalibrationRun, error) {
	var run domain.CalibrationRun
	err := q.db.QueryRow(ctx, `
SELECT id::text,station_id::text,station_version,status,started_at,finished_at,report,created_by::text,created_at
FROM calibration_runs WHERE id=$1`, id).Scan(&run.ID, &run.StationID, &run.StationVersion, &run.Status,
		&run.StartedAt, &run.FinishedAt, &run.Report, &run.CreatedBy, &run.CreatedAt)
	return run, mapError(err)
}

func (q *queries) CompleteCalibration(ctx context.Context, run domain.CalibrationRun, station domain.SensorStation, expectedVersion int64) error {
	tag, err := q.db.Exec(ctx, `
UPDATE calibration_runs SET status=$2,finished_at=$3,report=$4
WHERE id=$1 AND status='running'`, run.ID, run.Status, run.FinishedAt, run.Report)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	tag, err = q.db.Exec(ctx, `
UPDATE sensor_stations SET status=$2,calibration_due=$3,version=$4,updated_at=$5
WHERE id=$1 AND version=$6+1 AND status='calibrating'`, station.ID, station.Status, station.CalibrationDue,
		station.Version, station.UpdatedAt, expectedVersion)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}
