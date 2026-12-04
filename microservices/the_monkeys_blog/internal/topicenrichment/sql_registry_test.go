package topicenrichment

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/the-monkeys/the_monkeys/common/topicsemantics"
)

func TestPublicRegistryIncludesSpellingVariantsBeforeArticlePagination(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	resolver, _ := NewSQLRegistry(db)
	mock.ExpectQuery("JOIN topic_senses").WillReturnRows(sqlmock.NewRows([]string{"id", "topic_id", "sense_slug", "display_label", "category", "description"}).
		AddRow("sense-one", 7, "ai-model", "AI model", "Technology", "Model").
		AddRow("sense-two", 8, "ai-model", "Other model", "Technology", "model"))
	rows, err := resolver.PublicSenses(context.Background(), []string{"Model"})
	if err != nil || len(rows) != 2 || rows[0].TopicID == rows[1].TopicID {
		t.Fatalf("lost cross-page registry conflict: %+v %v", rows, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDirectoryMeaningSearchUsesLiteralSQLParameterAndActiveDefinitions(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	registry, _ := NewSQLRegistry(db)
	mock.ExpectQuery("SELECT DISTINCT t.description.*s.active.*strpos.*LIMIT 2001").WithArgs("%Fashion_").WillReturnRows(sqlmock.NewRows([]string{"description"}).AddRow("Model"))
	labels, err := registry.SearchTopicLabels(context.Background(), "%Fashion_")
	if err != nil || len(labels) != 1 || labels[0] != "Model" {
		t.Fatalf("bad meaning candidate query: %+v %v", labels, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryLookupRetainsAuthorTopicIdentity(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	resolver, err := NewSQLRegistry(db)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT id, description FROM topics").WithArgs(`{"model"}`).WillReturnRows(sqlmock.NewRows([]string{"id", "description"}).AddRow(7, "Model"))
	mock.ExpectQuery("FROM topic_senses").WillReturnRows(sqlmock.NewRows([]string{"id", "topic_id", "sense_slug", "display_label", "category", "definition", "taxonomy_version", "active", "definition_version"}).AddRow("sense-ai", 7, "ai-model", "AI model", "Technology", "Machine learning", "v1", true, 1))
	rows, err := resolver.Resolve(context.Background(), []string{" model ", "Model"})
	if err != nil || len(rows) != 1 || rows[0].TopicLabel != "Model" || rows[0].Sense.TopicID != 7 {
		t.Fatalf("%+v %v", rows, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestEmptyAndCanceledRegistryLookupsAvoidSQL(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	resolver, _ := NewSQLRegistry(db)
	if rows, err := resolver.Resolve(context.Background(), nil); err != nil || len(rows) != 0 {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := resolver.Resolve(ctx, []string{"model"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryLookupCarriesExactAuthoredSpelling(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	resolver, _ := NewSQLRegistry(db)
	mock.ExpectQuery("SELECT id, description FROM topics").WithArgs(`{"model"}`).WillReturnRows(sqlmock.NewRows([]string{"id", "description"}).AddRow(7, "Model"))
	mock.ExpectQuery("FROM topic_senses").WillReturnRows(sqlmock.NewRows([]string{"id", "topic_id", "sense_slug", "display_label", "category", "definition", "taxonomy_version", "active", "definition_version"}).AddRow("sense-ai", 7, "ai-model", "AI model", "Technology", "Machine learning", "v1", true, 1))
	rows, err := resolver.Resolve(context.Background(), []string{"model"})
	if err != nil || len(rows) != 1 || rows[0].TopicLabel != "model" {
		t.Fatalf("assignment lost authored spelling: %+v %v", rows, err)
	}
}
func TestMalformedSourceDoesNotStallLaterCatalogueEntries(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	registry, _ := NewSQLRegistry(db)
	s := source()
	s.Tags = []string{""}
	store := &catalogueFixture{sourceFixture: &sourceFixture{current: s}, items: []topicsemantics.SourceSnapshot{s}}
	e := &embedFixture{}
	p, _ := New(store, registry, e, &vectorFixture{}, topicsemantics.Thresholds{MinConfidence: .8, MinMargin: .1})
	runner, _ := NewRunner(store, p, 2)
	batch, err := runner.RunOnce(context.Background(), false)
	if err != nil || batch.Skipped != 1 || !batch.VisitedCycle || e.calls != 0 {
		t.Fatalf("%+v %v", batch, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDuplicateExactRegistryLabelsAbstain(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	resolver, _ := NewSQLRegistry(db)
	mock.ExpectQuery("SELECT id, description FROM topics").WithArgs(`{"model"}`).WillReturnRows(sqlmock.NewRows([]string{"id", "description"}).AddRow(7, "Model").AddRow(8, "Model"))
	rows, err := resolver.Resolve(context.Background(), []string{"Model"})
	if err != nil || len(rows) != 0 {
		t.Fatalf("ambiguous authored topic was resolved: %+v %v", rows, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
