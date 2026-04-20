package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	sqlFiringA = `UPDATE alert_state SET total_fires=total_fires+1, last_change_at=now()
	              WHERE fingerprint=$1 AND last_status='firing';`
	sqlFiringB = `UPDATE alert_state SET last_status='firing', open_started_at=$2, last_change_at=now(),
	                             total_fires=total_fires+1, rule_uid=$3, rule_name=$4,
	                             namespace=COALESCE($5,namespace), deployment=COALESCE($6,deployment), pod=COALESCE($7,pod)
	              WHERE fingerprint=$1 AND last_status='resolved';`
	sqlFiringC = `INSERT INTO alert_state (fingerprint,rule_uid,rule_name,last_status,first_fired_at,last_change_at,
	                             open_started_at,total_fires,namespace,deployment,pod)
	              SELECT $1,$3,$4,'firing',$2,now(),$2,1,$5,$6,$7
	              WHERE NOT EXISTS (SELECT 1 FROM alert_state WHERE fingerprint=$1);`
	sqlFiringEpisode = `INSERT INTO alert_episodes (fingerprint,rule_uid,rule_name,namespace,deployment,pod,started_at,labels)
	                    SELECT $1,$3,$4,$5,$6,$7,$2,$8::jsonb
	                    WHERE NOT EXISTS (SELECT 1 FROM alert_episodes WHERE fingerprint=$1 AND started_at=$2);`

	sqlResolveEpisode = `UPDATE alert_episodes
	                     SET resolved_at=$3,
	                         duration_seconds = EXTRACT(EPOCH FROM (COALESCE($3, now()) - started_at))::bigint
	                     WHERE fingerprint=$1 AND started_at=$2 AND resolved_at IS NULL;`
	sqlResolveState = `UPDATE alert_state
	                   SET last_status='resolved', last_change_at=now(),
	                       open_duration_seconds = open_duration_seconds
	                         + COALESCE(EXTRACT(EPOCH FROM ($3 - COALESCE(open_started_at,$2)))::bigint,0),
	                       open_started_at=NULL
	                   WHERE fingerprint=$1;`
)

func withTx(ctx context.Context, db *pgxpool.Pool, fn func(pgx.Tx) error) error {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		} else {
			_ = tx.Commit(ctx)
		}
	}()
	err = fn(tx)
	return err
}

func ApplyFiring(ctx context.Context, db *pgxpool.Pool,
	fingerprint string, startsAt any, ruleUID, ruleName, namespace, deployment, pod string, labelsJSON []byte,
) error {
	return withTx(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, sqlFiringA, fingerprint); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, sqlFiringB, fingerprint, startsAt, ruleUID, ruleName, namespace, deployment, pod); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, sqlFiringC, fingerprint, startsAt, ruleUID, ruleName, namespace, deployment, pod); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, sqlFiringEpisode, fingerprint, startsAt, ruleUID, ruleName, namespace, deployment, pod, labelsJSON); err != nil {
			return err
		}
		return nil
	})
}

func ApplyResolved(ctx context.Context, db *pgxpool.Pool,
	fingerprint string, startsAt any, endsAt any,
) error {
	return withTx(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, sqlResolveEpisode, fingerprint, startsAt, endsAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, sqlResolveState, fingerprint, startsAt, endsAt); err != nil {
			return err
		}
		return nil
	})
}

func ResolveLifecycleFingerprint(ctx context.Context, db *pgxpool.Pool, incomingFingerprint, legacyFingerprint string, startsAt time.Time) (string, error) {
	incomingFingerprint = strings.TrimSpace(incomingFingerprint)
	legacyFingerprint = strings.TrimSpace(legacyFingerprint)
	if incomingFingerprint == "" {
		return legacyFingerprint, nil
	}
	if legacyFingerprint == "" || legacyFingerprint == incomingFingerprint {
		return incomingFingerprint, nil
	}

	candidates := []string{incomingFingerprint, legacyFingerprint}
	var chosen string
	const episodeSQL = `
SELECT fingerprint
FROM alert_episodes
WHERE started_at = $1
  AND resolved_at IS NULL
  AND fingerprint = ANY($2)
ORDER BY CASE WHEN fingerprint = $3 THEN 0 ELSE 1 END
LIMIT 1;`
	if err := db.QueryRow(ctx, episodeSQL, startsAt, candidates, incomingFingerprint).Scan(&chosen); err == nil {
		return chosen, nil
	} else if err != pgx.ErrNoRows {
		return incomingFingerprint, err
	}

	const stateSQL = `
SELECT fingerprint
FROM alert_state
WHERE last_status = 'firing'
  AND COALESCE(open_started_at, first_fired_at) = $1
  AND fingerprint = ANY($2)
ORDER BY CASE WHEN fingerprint = $3 THEN 0 ELSE 1 END
LIMIT 1;`
	if err := db.QueryRow(ctx, stateSQL, startsAt, candidates, incomingFingerprint).Scan(&chosen); err == nil {
		return chosen, nil
	} else if err != pgx.ErrNoRows {
		return incomingFingerprint, err
	}

	return incomingFingerprint, nil
}
