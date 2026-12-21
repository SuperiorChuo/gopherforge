// Package dbschema controls whether business processes may initialize database structure.
package dbschema

import (
	"fmt"
	"os"
	"strings"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
)

const RequiredVersion = 96

// StartupDDL returns true for the existing development workflow. In verify mode
// the independent migrator owns DDL. Check the actual migration, since older
// installations and fresh databases have different migration histories.
func StartupDDL(db *gorm.DB) (bool, error) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("GAK_SCHEMA_MODE")))
	switch mode {
	case "", "auto":
		return true, nil
	case "verify":
		var applied bool
		err := dbscope.System(db).Raw(`SELECT COALESCE((SELECT is_applied FROM public.goose_db_version
			WHERE version_id = ? ORDER BY id DESC LIMIT 1), false)`, RequiredVersion).Scan(&applied).Error
		if err != nil {
			return false, fmt.Errorf("verify database migration %d: %w", RequiredVersion, err)
		}
		if !applied {
			return false, fmt.Errorf("database migration %d is required; run the independent migrator before starting services", RequiredVersion)
		}
		return false, nil
	default:
		return false, fmt.Errorf("invalid GAK_SCHEMA_MODE %q (expected auto or verify)", mode)
	}
}
