package store

import (
	"context"
	"sync"
	"time"
)

// singletonLockKey guards "only one app instance serves at a time". Live
// collaboration state (per-note hubs) lives in process memory, so two
// instances serving the same note concurrently could lose edits.
const singletonLockKey = 727275

// AcquireSingleton blocks until this process holds the instance lock. The
// returned channel is closed if the lock is lost (connection dropped, e.g. a
// database failover); the caller must stop serving then.
func (s *Store) AcquireSingleton(ctx context.Context, log func(msg string)) (lost <-chan struct{}, release func(), err error) {
	pc, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, nil, err
	}
	conn := pc.Hijack() // keep this connection out of the pool for the process lifetime
	for {
		var ok bool
		if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, singletonLockKey).Scan(&ok); err != nil {
			conn.Close(context.Background())
			return nil, nil, err
		}
		if ok {
			break
		}
		log("another instance is serving; waiting for it to stop")
		select {
		case <-ctx.Done():
			conn.Close(context.Background())
			return nil, nil, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	lostCh := make(chan struct{})
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				pctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				err := conn.Ping(pctx)
				cancel()
				if err != nil {
					close(lostCh)
					return
				}
			}
		}
	}()
	var once sync.Once
	release = func() {
		once.Do(func() {
			close(stop)
			conn.Close(context.Background()) // closing the session releases the lock
		})
	}
	return lostCh, release, nil
}
