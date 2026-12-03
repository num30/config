package lib

import (
	"testing"

	"github.com/creasty/defaults"
	"github.com/stretchr/testify/assert"
)

func Test_GetConnString(t *testing.T) {
	tests := []struct {
		name string
		db   PostgresqlDb
		want string
	}{
		{
			name: "ssl disabled",
			db:   PostgresqlDb{Host: "h", Username: "u", Password: "p", DbName: "d", Port: 1234},
			want: "host=h user=u password=p database=d port=1234 sslmode=disable",
		},
		{
			name: "ssl enabled",
			db:   PostgresqlDb{Host: "h", Username: "u", Password: "p", DbName: "d", Port: 1234, SslEnabled: true},
			want: "host=h user=u password=p database=d port=1234 sslmode=enable",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.db.GetConnString())
		})
	}
}

func Test_PostgresqlDbDefaults(t *testing.T) {
	db := &PostgresqlDb{DbName: "mydb"}
	assert.NoError(t, defaults.Set(db))
	assert.Equal(t, "host=localhost user=postgres password=pass database=mydb port=5432 sslmode=disable", db.GetConnString())
}
