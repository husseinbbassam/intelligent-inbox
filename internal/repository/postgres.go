package repository

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
)

// NewDB opens a GORM connection to Postgres and auto-migrates the schema.
func NewDB(dsn string) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		// Queries contain the ingested payloads, so log them without their values,
		// and only when they fail or are slow.
		Logger: logger.New(log.Default(), logger.Config{
			SlowThreshold:             time.Second,
			LogLevel:                  logger.Warn,
			IgnoreRecordNotFoundError: true,
			ParameterizedQueries:      true,
		}),
	})
	if err != nil {
		return nil, fmt.Errorf("open postgres connection: %w", err)
	}

	if err = db.AutoMigrate(
		&domain.IngestedRecord{},
		&domain.HumanFeedback{},
	); err != nil {
		return nil, fmt.Errorf("auto-migrate schema: %w", err)
	}

	log.Println("database connection established and schema migrated")
	return db, nil
}

// mapError turns database errors the caller can act on into domain errors.
func mapError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.ErrNotFound
	}
	// SQLSTATE class 22 is "data exception": valid JSON that Postgres cannot
	// store, such as a string containing \u0000.
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
		return fmt.Errorf("%w: the database cannot store this value", domain.ErrInvalidInput)
	}
	return err
}
