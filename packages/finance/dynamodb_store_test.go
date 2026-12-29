package finance

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/emerson/emerbot/packages/domain"
	"github.com/emerson/emerbot/packages/dynamostore/dynamotest"
)

// These tests drive DynamoDBStore through its real request path against an
// in-memory table (dynamotest), so the key layout, the GSI2 range conditions
// and the filter expressions are all exercised as written — not stubbed out.

const testTable = "emerbot-finance-test"

// newStore returns a store over an empty table shaped like the deployed one:
// PK/SK primary key plus both GSIs, registered under the names the real table
// uses. The names matter: the fake used to register GSI1 as plain "GSI1" while
// the deployed table calls it "GSI1-Category", which was harmless only for as
// long as nothing queried it.
func newStore(t *testing.T, pageSize int) (*DynamoDBStore, *dynamotest.Table) {
	t.Helper()
	tbl := dynamotest.New(dynamotest.Config{
		Name: testTable,
		Key:  dynamotest.Key{Hash: "PK", Range: "SK"},
		GSIs: map[string]dynamotest.Key{
			gsi2IndexName: {Hash: "GSI2PK", Range: "GSI2SK"},
			gsi1IndexName: {Hash: "GSI1PK", Range: "GSI1SK"},
		},
		PageSize: pageSize,
	})
	return NewDynamoDBStoreWithClient(tbl, testTable), tbl
}

func date(t *testing.T, s string) domain.CalendarDate {
	t.Helper()
	d, err := domain.ParseCalendarDate(s)
	if err != nil {
		t.Fatalf("parse date %q: %v", s, err)
	}
	return d
}

func dateP(t *testing.T, s string) *domain.CalendarDate {
	t.Helper()
	d := date(t, s)
	return &d
}

func day(t *testing.T, s string) *time.Time {
	t.Helper()
	parsed, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatalf("parse day %q: %v", s, err)
	}
	return &parsed
}

type entryOpt func(*domain.FinancialEntry)

func withDue(t *testing.T, s string) entryOpt {
	return func(e *domain.FinancialEntry) { e.DueDate = dateP(t, s) }
}

func withCategory(c string) entryOpt {
	return func(e *domain.FinancialEntry) { e.Category = c }
}

func withDescription(d string) entryOpt {
	return func(e *domain.FinancialEntry) { e.Description = d }
}

// withIncome makes the entry a sale, the ordinary income an app writes today.
// The origin is spelled out so faturamento does not depend on
// domain.IsRevenue's migration shim: an income entry with no origin at all is
// legacy data, and only the shim's own test should build one.
func withIncome() entryOpt {
	return withOrigin(domain.OriginVenda)
}

// withOrigin marks an income entry's origin, for the inflows that are not
// sales — a loan, a partner's capital — and so must stay out of faturamento.
func withOrigin(o domain.IncomeOrigin) entryOpt {
	return func(e *domain.FinancialEntry) {
		e.Type = domain.EntryTypeIncome
		e.Origin = o
	}
}

func withPaid(t *testing.T, on string) entryOpt {
	return func(e *domain.FinancialEntry) {
		e.PaymentStatus = domain.PaymentStatusPaid
		e.PaymentDate = dateP(t, on)
	}
}

// withMethod records how the entry was settled, in the user's own words
// (ADR-026). Only meaningful together with withPaid.
func withMethod(m string) entryOpt {
	return func(e *domain.FinancialEntry) { e.PaymentMethod = m }
}

// entry builds a valid pending expense; opts adjust it.
func entry(t *testing.T, id, txDate string, amount domain.Money, opts ...entryOpt) domain.FinancialEntry {
	t.Helper()
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	e := domain.FinancialEntry{
		UserID:          "u1",
		EntryID:         domain.EntryID(id),
		TransactionDate: date(t, txDate),
		Amount:          amount,
		Category:        "mercado",
		Description:     "compra",
		Type:            domain.EntryTypeExpense,
		PaymentStatus:   domain.PaymentStatusPending,
		Source:          domain.SourceManual,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	for _, opt := range opts {
		opt(&e)
	}
	return e
}

func save(t *testing.T, s *DynamoDBStore, entries ...domain.FinancialEntry) {
	t.Helper()
	for _, e := range entries {
		if err := s.SaveEntry(context.Background(), e); err != nil {
			t.Fatalf("save entry %s: %v", e.EntryID, err)
		}
	}
}

func ids(entries []domain.FinancialEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, string(e.EntryID))
	}
	return out
}

func assertIDs(t *testing.T, got []domain.FinancialEntry, want ...string) {
	t.Helper()
	gotIDs := strings.Join(ids(got), ",")
	if gotIDs != strings.Join(want, ",") {
		t.Fatalf("entry ids = [%s], want [%s]", gotIDs, strings.Join(want, ","))
	}
}

func list(t *testing.T, s *DynamoDBStore, filter EntryFilter) []domain.FinancialEntry {
	t.Helper()
	got, err := s.ListEntries(context.Background(), "u1", filter)
	if err != nil {
		t.Fatalf("list entries: %v", err)
	}
	return got
}

// --- entries ---

func TestSaveAndListEntriesRoundTrip(t *testing.T) {
	s, _ := newStore(t, 0)
	original := entry(t, "e1", "2026-07-10", 12345,
		withCategory("aluguel"), withDescription("Aluguel da Loja"), withPaid(t, "2026-07-11"))
	save(t, s, original)

	got := list(t, s, EntryFilter{})
	if len(got) != 1 {
		t.Fatalf("got %d entries, want 1", len(got))
	}
	// Every field must survive the marshal/unmarshal round trip unchanged.
	if diff := entryDiff(original, got[0]); diff != "" {
		t.Fatalf("entry changed on round trip: %s", diff)
	}
}

// TestPendingEntryStaysOutOfTheCashIndex is the sparse-GSI1 contract, and the
// reason entryItem's GSI1 tags carry omitempty.
//
// Without omitempty the marshaller writes GSI1PK/GSI1SK as empty strings. Real
// DynamoDB rejects an empty string in a key attribute, so every /pagar and
// /receber would 500 in production — while the in-memory fake, which used to
// check only that the attribute was present, accepted it and even returned the
// item from index queries. Both halves are asserted here: the attributes must
// be absent, and a paid entry must carry the payment date as its sort key.
func TestPendingEntryStaysOutOfTheCashIndex(t *testing.T) {
	s, tbl := newStore(t, 0)
	save(t, s, entry(t, "pending", "2026-07-10", 5000, withDue(t, "2026-08-01")))
	save(t, s, entry(t, "paid", "2026-07-11", 7000, withPaid(t, "2026-07-20")))

	byID := map[string]map[string]types.AttributeValue{}
	for _, item := range tbl.Items() {
		id := item["EntryID"].(*types.AttributeValueMemberS).Value
		byID[id] = item
	}

	if _, ok := byID["pending"]["GSI1PK"]; ok {
		t.Error("pending entry carries GSI1PK; it must be absent, not empty — money that has not moved is not cash")
	}
	if _, ok := byID["pending"]["GSI1SK"]; ok {
		t.Error("pending entry carries GSI1SK; it must be absent, not empty")
	}

	sk, ok := byID["paid"]["GSI1SK"].(*types.AttributeValueMemberS)
	if !ok {
		t.Fatalf("paid entry is missing GSI1SK: %v", byID["paid"]["GSI1SK"])
	}
	if want := "2026-07-20#paid"; sk.Value != want {
		t.Errorf("GSI1SK = %q, want %q (the day the money moved, not the transaction date)", sk.Value, want)
	}
}

func TestSaveEntryRejectsInvalidEntry(t *testing.T) {
	s, tbl := newStore(t, 0)
	bad := entry(t, "e1", "2026-07-10", -5) // negative amount

	if err := s.SaveEntry(context.Background(), bad); err == nil {
		t.Fatal("expected SaveEntry to reject a negative amount")
	}
	if tbl.Len() != 0 {
		t.Fatal("an invalid entry must never reach the table")
	}
}

func TestListEntriesOrdersByEffectiveDateDescending(t *testing.T) {
	s, _ := newStore(t, 0)
	save(
		t, s,
		entry(t, "jan", "2026-01-10", 100),
		entry(t, "dec", "2026-01-10", 100, withDue(t, "2026-12-20")), // registered in Jan, due in Dec
		entry(t, "jul", "2026-07-10", 100),
	)

	assertIDs(t, list(t, s, EntryFilter{}), "dec", "jul", "jan")
}

func TestListEntriesDateRangeUsesEffectiveDate(t *testing.T) {
	s, _ := newStore(t, 0)
	save(
		t, s,
		entry(t, "installment", "2026-07-10", 100, withDue(t, "2026-12-20")),
		entry(t, "julho", "2026-07-15", 100),
	)

	// The December installment was registered in July but must only surface
	// when December is queried — that is the whole point of the GSI2 layout.
	assertIDs(t, list(t, s, EntryFilter{From: day(t, "2026-07-01"), To: day(t, "2026-07-31")}), "julho")
	assertIDs(t, list(t, s, EntryFilter{From: day(t, "2026-12-01"), To: day(t, "2026-12-31")}), "installment")
}

func TestListEntriesRangeIncludesTheLastDay(t *testing.T) {
	s, _ := newStore(t, 0)
	save(t, s, entry(t, "lastday", "2026-07-31", 100))

	// The upper bound is built as "<to>#\xff" precisely so an entry whose
	// GSI2SK carries a trailing id still falls inside an inclusive range.
	assertIDs(t, list(t, s, EntryFilter{From: day(t, "2026-07-01"), To: day(t, "2026-07-31")}), "lastday")
}

func TestListEntriesOpenEndedRanges(t *testing.T) {
	s, _ := newStore(t, 0)
	save(
		t, s,
		entry(t, "old", "2026-01-10", 100),
		entry(t, "new", "2026-09-10", 100),
	)

	assertIDs(t, list(t, s, EntryFilter{From: day(t, "2026-06-01")}), "new")
	assertIDs(t, list(t, s, EntryFilter{To: day(t, "2026-06-01")}), "old")
}

func TestListEntriesFilters(t *testing.T) {
	s, _ := newStore(t, 0)
	save(
		t, s,
		entry(t, "e1", "2026-07-10", 100, withCategory("mercado"), withDescription("Pão na Padaria")),
		entry(t, "e2", "2026-07-11", 200, withCategory("aluguel"), withDescription("Aluguel"), withPaid(t, "2026-07-11")),
		entry(t, "e3", "2026-07-12", 300, withCategory("mercado"), withDescription("feira"), withIncome()),
	)

	cases := []struct {
		name   string
		filter EntryFilter
		want   []string
	}{
		{"by category", EntryFilter{Category: "mercado"}, []string{"e3", "e1"}},
		{"by status", EntryFilter{Status: domain.PaymentStatusPaid}, []string{"e2"}},
		{"by type", EntryFilter{Type: domain.EntryTypeIncome}, []string{"e3"}},
		// Description search must be case-insensitive, which is why the store
		// keeps a lowercased copy of the field to match against.
		{"by description, case-insensitive", EntryFilter{Description: "PADARIA"}, []string{"e1"}},
		{"combined", EntryFilter{Category: "mercado", Type: domain.EntryTypeExpense}, []string{"e1"}},
		{"no match", EntryFilter{Category: "inexistente"}, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertIDs(t, list(t, s, tc.filter), tc.want...)
		})
	}
}

func TestListEntriesLimitAndCursorPageWithoutLoss(t *testing.T) {
	s, _ := newStore(t, 0)
	// Three entries share one effective date, so a date-only cursor would
	// straddle the page boundary and silently drop one of them.
	save(
		t, s,
		entry(t, "a", "2026-07-10", 100),
		entry(t, "b", "2026-07-10", 100),
		entry(t, "c", "2026-07-10", 100),
		entry(t, "d", "2026-07-09", 100),
	)

	first := list(t, s, EntryFilter{Limit: 2})
	if len(first) != 2 {
		t.Fatalf("first page has %d entries, want 2", len(first))
	}

	last := first[len(first)-1]
	cursor := EffectiveDate(last).Format("2006-01-02") + "#" + string(last.EntryID)
	second := list(t, s, EntryFilter{Limit: 2, Cursor: cursor})

	seen := append(ids(first), ids(second)...)
	if len(seen) != 4 {
		t.Fatalf("paging returned %d entries in total, want all 4: %v", len(seen), seen)
	}
	unique := map[string]bool{}
	for _, id := range seen {
		if unique[id] {
			t.Fatalf("entry %q was returned on both pages: %v", id, seen)
		}
		unique[id] = true
	}
}

func TestListEntriesReadsEveryPage(t *testing.T) {
	s, tbl := newStore(t, 2) // force the store's pagination loop to run
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		save(t, s, entry(t, id, "2026-07-10", 100))
	}

	if got := list(t, s, EntryFilter{}); len(got) != 5 {
		t.Fatalf("got %d entries across pages, want 5", len(got))
	}
	if tbl.Calls("Query") < 3 {
		t.Fatalf("expected at least 3 Query calls for 5 items at 2 per page, got %d", tbl.Calls("Query"))
	}
}

func TestListEntriesPropagatesQueryError(t *testing.T) {
	s, tbl := newStore(t, 0)
	boom := errors.New("dynamo is down")
	tbl.FailNext("Query", boom)

	_, err := s.ListEntries(context.Background(), "u1", EntryFilter{})
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want it to wrap %v", err, boom)
	}
}

func TestListEntriesRejectsCorruptStoredItem(t *testing.T) {
	s, tbl := newStore(t, 0)
	// An item that survives unmarshalling but violates a domain invariant
	// (amount 0) must surface as an error, not as a zero-valued entry.
	err := tbl.Seed(map[string]types.AttributeValue{
		"PK":     &types.AttributeValueMemberS{Value: "USER#u1"},
		"SK":     &types.AttributeValueMemberS{Value: "ENTRY#2026-07-10#bad"},
		"GSI2PK": &types.AttributeValueMemberS{Value: "USER#u1"},
		"GSI2SK": &types.AttributeValueMemberS{Value: "2026-07-10#bad"},
		"UserID": &types.AttributeValueMemberS{Value: "u1"},
		"Date":   &types.AttributeValueMemberS{Value: "2026-07-10"},
		"Amount": &types.AttributeValueMemberN{Value: "0"},
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	if _, err := s.ListEntries(context.Background(), "u1", EntryFilter{}); err == nil {
		t.Fatal("expected an error for an entry that fails validation")
	}
}

func TestListEntriesIgnoresOtherUsersAndNonEntryItems(t *testing.T) {
	s, _ := newStore(t, 0)
	ctx := context.Background()

	save(t, s, entry(t, "mine", "2026-07-10", 100))
	other := entry(t, "theirs", "2026-07-10", 100)
	other.UserID = "u2"
	save(t, s, other)

	// Goals and categories live in the same partition but carry no GSI2
	// attributes, so the entries index must never see them.
	if err := s.SaveGoal(ctx, domain.Goal{UserID: "u1", Month: "2026-07", RevenueTarget: 1}); err != nil {
		t.Fatalf("save goal: %v", err)
	}
	if err := s.SaveCategory(ctx, domain.Category{UserID: "u1", Slug: "mercado", Label: "Mercado"}); err != nil {
		t.Fatalf("save category: %v", err)
	}

	assertIDs(t, list(t, s, EntryFilter{}), "mine")
}

func TestSaveEntriesWritesInAtomicChunks(t *testing.T) {
	s, tbl := newStore(t, 0)
	ctx := context.Background()

	entries := make([]domain.FinancialEntry, 0, 150)
	for i := range 150 {
		entries = append(entries, entry(t, string(rune('A'+i%26))+string(rune('a'+i/26)), "2026-07-10", 100))
	}

	if err := s.SaveEntries(ctx, entries); err != nil {
		t.Fatalf("save entries: %v", err)
	}
	// 150 entries must be split into two transactions, since DynamoDB caps
	// TransactWriteItems at 100 items.
	if got := tbl.Calls("TransactWriteItems"); got != 2 {
		t.Fatalf("TransactWriteItems calls = %d, want 2", got)
	}
	if got := len(list(t, s, EntryFilter{})); got != 150 {
		t.Fatalf("stored %d entries, want 150", got)
	}
}

func TestSaveEntriesEmptySliceIsNoOp(t *testing.T) {
	s, tbl := newStore(t, 0)
	if err := s.SaveEntries(context.Background(), nil); err != nil {
		t.Fatalf("save no entries: %v", err)
	}
	if tbl.Calls("TransactWriteItems") != 0 {
		t.Fatal("saving nothing must not issue a write")
	}
}

func TestSaveEntriesReportsFailingChunk(t *testing.T) {
	s, tbl := newStore(t, 0)
	entries := make([]domain.FinancialEntry, 0, 150)
	for i := range 150 {
		entries = append(entries, entry(t, string(rune('A'+i%26))+string(rune('a'+i/26)), "2026-07-10", 100))
	}
	// Fail the *second* chunk: the error must name which range failed, since
	// the first chunk stays committed.
	tbl.FailNext("TransactWriteItems", nil)
	tbl.FailNext("TransactWriteItems", errors.New("throughput exceeded"))

	err := s.SaveEntries(context.Background(), entries)
	if err == nil || !strings.Contains(err.Error(), "100-150") {
		t.Fatalf("error = %v, want it to name the failing chunk 100-150", err)
	}
}

func TestGetEntryReadsOneItemByItsKey(t *testing.T) {
	s, tbl := newStore(t, 0)
	ctx := context.Background()
	save(t, s, entry(t, "e1", "2026-07-10", 100), entry(t, "e2", "2026-07-11", 200))

	got, err := s.GetEntry(ctx, "u1", date(t, "2026-07-11"), "e2")
	if err != nil {
		t.Fatalf("get entry: %v", err)
	}
	if got.Amount != 200 {
		t.Fatalf("amount = %d, want 200", got.Amount)
	}
	// The point of carrying the date: the row is addressed, not searched for.
	// This used to read the user's whole partition on every lookup.
	if tbl.Calls("GetItem") != 1 || tbl.Calls("Query") != 0 {
		t.Fatalf("GetItem=%d Query=%d, want exactly one keyed read",
			tbl.Calls("GetItem"), tbl.Calls("Query"))
	}

	if _, err := s.GetEntry(ctx, "u1", date(t, "2026-07-11"), "missing"); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("unknown id error = %v, want ErrEntryNotFound", err)
	}
	// The date is half the key, so the right id under the wrong date addresses
	// a row that does not exist.
	if _, err := s.GetEntry(ctx, "u1", date(t, "2026-07-10"), "e2"); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("wrong-date error = %v, want ErrEntryNotFound", err)
	}
}

func TestFindEntryByIDScansThePartition(t *testing.T) {
	s, _ := newStore(t, 0)
	ctx := context.Background()
	save(t, s, entry(t, "e1", "2026-07-10", 100), entry(t, "e2", "2026-07-11", 200))

	got, err := s.FindEntryByID(ctx, "u1", "e2")
	if err != nil || got.Amount != 200 {
		t.Fatalf("find = %+v (err %v), want the entry with no date supplied", got, err)
	}
	if _, err := s.FindEntryByID(ctx, "u1", "missing"); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("error = %v, want ErrEntryNotFound", err)
	}
}

func TestUpdateEntryInPlaceWhenDateUnchanged(t *testing.T) {
	s, tbl := newStore(t, 0)
	ctx := context.Background()
	save(t, s, entry(t, "e1", "2026-07-10", 100))

	previous := entry(t, "e1", "2026-07-10", 100)
	updated := entry(t, "e1", "2026-07-10", 999, withDescription("corrigido"))
	if err := s.UpdateEntry(ctx, previous, updated); err != nil {
		t.Fatalf("update entry: %v", err)
	}

	got := list(t, s, EntryFilter{})
	if len(got) != 1 || got[0].Amount != 999 || got[0].Description != "corrigido" {
		t.Fatalf("got %+v, want a single entry updated to 999/corrigido", got)
	}
	// Same sort key, so a plain conditional put suffices — no transaction, and
	// no read: the caller already handed over the row being replaced.
	if tbl.Calls("TransactWriteItems") != 0 {
		t.Fatal("an in-place update must not open a transaction")
	}
	if tbl.Calls("Query") != 1 || tbl.Calls("GetItem") != 0 {
		t.Fatalf("Query=%d GetItem=%d, want no read beyond the list this test makes itself",
			tbl.Calls("Query"), tbl.Calls("GetItem"))
	}
}

func TestUpdateEntryMovesItemWhenDateChanges(t *testing.T) {
	s, tbl := newStore(t, 0)
	ctx := context.Background()
	save(t, s, entry(t, "e1", "2026-07-10", 100))

	previous := entry(t, "e1", "2026-07-10", 100)
	moved := entry(t, "e1", "2026-08-20", 100)
	if err := s.UpdateEntry(ctx, previous, moved); err != nil {
		t.Fatalf("update entry: %v", err)
	}

	got := list(t, s, EntryFilter{})
	if len(got) != 1 {
		// The old sort key must be deleted in the same transaction as the new
		// put, or the entry would exist twice under two dates.
		t.Fatalf("got %d entries after moving the date, want 1: %v", len(got), ids(got))
	}
	if got[0].TransactionDate.String() != "2026-08-20" {
		t.Fatalf("date = %s, want 2026-08-20", got[0].TransactionDate)
	}
	if tbl.Calls("TransactWriteItems") != 1 {
		t.Fatalf("expected the move to run as one transaction, got %d", tbl.Calls("TransactWriteItems"))
	}
}

func TestUpdateEntryRejectsUnknownAndInvalid(t *testing.T) {
	s, _ := newStore(t, 0)
	ctx := context.Background()

	// Existence is enforced by a condition on the write rather than by a read
	// first, so this must still fail instead of creating the row.
	ghost := entry(t, "ghost", "2026-07-10", 100)
	if err := s.UpdateEntry(ctx, ghost, ghost); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("error = %v, want ErrEntryNotFound updating an entry that does not exist", err)
	}
	// Same for a move whose source row is not there: the transaction must be
	// cancelled, not land a duplicate under the new date.
	movedGhost := entry(t, "ghost", "2026-08-20", 100)
	if err := s.UpdateEntry(ctx, ghost, movedGhost); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("error = %v, want ErrEntryNotFound moving an entry that does not exist", err)
	}
	if got := list(t, s, EntryFilter{}); len(got) != 0 {
		t.Fatalf("table has %v, want nothing written for a failed update", ids(got))
	}

	previous := entry(t, "e1", "2026-07-10", 100)
	save(t, s, previous)
	if err := s.UpdateEntry(ctx, previous, entry(t, "e1", "2026-07-10", -1)); err == nil {
		t.Fatal("expected an error updating with an invalid amount")
	}
}

func TestDeleteEntry(t *testing.T) {
	s, _ := newStore(t, 0)
	ctx := context.Background()
	save(t, s, entry(t, "e1", "2026-07-10", 100), entry(t, "e2", "2026-07-11", 200))

	if err := s.DeleteEntry(ctx, "u1", date(t, "2026-07-10"), "e1"); err != nil {
		t.Fatalf("delete entry: %v", err)
	}
	assertIDs(t, list(t, s, EntryFilter{}), "e2")

	if err := s.DeleteEntry(ctx, "u1", date(t, "2026-07-10"), "missing"); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("error = %v, want ErrEntryNotFound deleting an unknown entry", err)
	}
	// DynamoDB's delete is idempotent, so without the condition a wrong date
	// would answer success and leave the row where it is.
	if err := s.DeleteEntry(ctx, "u1", date(t, "2026-01-01"), "e2"); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("error = %v, want ErrEntryNotFound deleting under the wrong date", err)
	}
	assertIDs(t, list(t, s, EntryFilter{}), "e2")
}

// --- summaries ---

func TestGoalRoundTrip(t *testing.T) {
	s, _ := newStore(t, 0)
	ctx := context.Background()
	goal := domain.Goal{UserID: "u1", Month: "2026-07", RevenueTarget: 500000, ExpenseTarget: 300000}

	if err := s.SaveGoal(ctx, goal); err != nil {
		t.Fatalf("save goal: %v", err)
	}
	got, err := s.GetGoal(ctx, "u1", "2026-07")
	if err != nil {
		t.Fatalf("get goal: %v", err)
	}
	if got != goal {
		t.Fatalf("goal = %+v, want %+v", got, goal)
	}

	if _, err := s.GetGoal(ctx, "u1", "2026-08"); err == nil {
		t.Fatal("expected an error for a month with no goal")
	}
}

func TestGoalGetPropagatesError(t *testing.T) {
	s, tbl := newStore(t, 0)
	boom := errors.New("read failed")
	tbl.FailNext("GetItem", boom)

	if _, err := s.GetGoal(context.Background(), "u1", "2026-07"); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want it to wrap %v", err, boom)
	}
}

func TestListCategoriesSortedAndScopedToUser(t *testing.T) {
	s, _ := newStore(t, 0)
	ctx := context.Background()
	for _, c := range []domain.Category{
		{UserID: "u1", Slug: "mercado", Label: "Mercado", Type: domain.EntryTypeExpense},
		{UserID: "u1", Slug: "aluguel", Label: "Aluguel", Type: domain.EntryTypeExpense, Default: true},
		{UserID: "u2", Slug: "outro", Label: "Outro"},
	} {
		if err := s.SaveCategory(ctx, c); err != nil {
			t.Fatalf("save category %s: %v", c.Slug, err)
		}
	}
	// An entry shares the partition; the CAT# prefix must exclude it.
	save(t, s, entry(t, "e1", "2026-07-10", 100))

	got, err := s.ListCategories(ctx, "u1")
	if err != nil {
		t.Fatalf("list categories: %v", err)
	}
	if len(got) != 2 || got[0].Slug != "aluguel" || got[1].Slug != "mercado" {
		t.Fatalf("categories = %+v, want aluguel then mercado", got)
	}
	if !got[0].Default || got[0].Label != "Aluguel" {
		t.Fatalf("first category lost its fields: %+v", got[0])
	}
}

func TestListCategoriesPropagatesError(t *testing.T) {
	s, tbl := newStore(t, 0)
	boom := errors.New("query failed")
	tbl.FailNext("Query", boom)

	if _, err := s.ListCategories(context.Background(), "u1"); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want it to wrap %v", err, boom)
	}
}

// --- notifications ---

func TestNotificationPrefsRoundTrip(t *testing.T) {
	s, _ := newStore(t, 0)
	ctx := context.Background()
	prefs := domain.NotificationPrefs{
		UserID: "u1", Phone: "+5511999999999",
	}

	if err := s.SaveNotificationPrefs(ctx, prefs); err != nil {
		t.Fatalf("save prefs: %v", err)
	}
	got, err := s.GetNotificationPrefs(ctx, "u1")
	if err != nil {
		t.Fatalf("get prefs: %v", err)
	}
	if got != prefs {
		t.Fatalf("prefs = %+v, want %+v", got, prefs)
	}

	if _, err := s.GetNotificationPrefs(ctx, "u2"); err == nil {
		t.Fatal("expected an error for a user with no prefs")
	}
}

func TestListNotificationPrefsScansEveryUser(t *testing.T) {
	s, _ := newStore(t, 2) // small pages, so the scan paginator must loop
	ctx := context.Background()
	for _, u := range []string{"u3", "u1", "u2"} {
		if err := s.SaveNotificationPrefs(ctx, domain.NotificationPrefs{UserID: u, Phone: "5511999999999"}); err != nil {
			t.Fatalf("save prefs %s: %v", u, err)
		}
	}
	// Entries and goals share the table; the scan filter must exclude them.
	save(t, s, entry(t, "e1", "2026-07-10", 100))
	if err := s.SaveGoal(ctx, domain.Goal{UserID: "u1", Month: "2026-07"}); err != nil {
		t.Fatalf("save goal: %v", err)
	}

	got, err := s.ListNotificationPrefs(ctx)
	if err != nil {
		t.Fatalf("list prefs: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d prefs, want 3: %+v", len(got), got)
	}
	// Sorted by UserID so the notifier's output is deterministic.
	if got[0].UserID != "u1" || got[1].UserID != "u2" || got[2].UserID != "u3" {
		t.Fatalf("prefs order = %+v, want u1, u2, u3", got)
	}
}

func TestListNotificationPrefsPropagatesError(t *testing.T) {
	s, tbl := newStore(t, 0)
	boom := errors.New("scan failed")
	tbl.FailNext("Scan", boom)

	if _, err := s.ListNotificationPrefs(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want it to wrap %v", err, boom)
	}
}

func TestNotificationLogDedupe(t *testing.T) {
	s, _ := newStore(t, 0)
	ctx := context.Background()

	sent, err := s.NotificationSent(ctx, "u1", "2026-07-20")
	if err != nil {
		t.Fatalf("notification sent: %v", err)
	}
	if sent {
		t.Fatal("nothing was recorded yet, so the key must read as unsent")
	}

	if err := s.RecordNotificationSent(ctx, "u1", "2026-07-20", time.Now()); err != nil {
		t.Fatalf("record notification: %v", err)
	}

	if sent, err = s.NotificationSent(ctx, "u1", "2026-07-20"); err != nil || !sent {
		t.Fatalf("sent = %v, err = %v — want the recorded key to read as sent", sent, err)
	}
	// A different day, and a different user, are separate keys.
	if sent, _ = s.NotificationSent(ctx, "u1", "2026-07-21"); sent {
		t.Fatal("a different day must not be deduped")
	}
	if sent, _ = s.NotificationSent(ctx, "u2", "2026-07-20"); sent {
		t.Fatal("a different user must not be deduped")
	}
}

func TestNotificationSentPropagatesError(t *testing.T) {
	s, tbl := newStore(t, 0)
	boom := errors.New("read failed")
	tbl.FailNext("GetItem", boom)

	if _, err := s.NotificationSent(context.Background(), "u1", "k"); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want it to wrap %v", err, boom)
	}
}

// entryDiff reports the first field that differs between two entries, so a
// round-trip failure names the field instead of dumping two structs.
func entryDiff(want, got domain.FinancialEntry) string {
	dateStr := func(d *domain.CalendarDate) string {
		if d == nil {
			return "<nil>"
		}
		return d.String()
	}
	checks := []struct {
		field     string
		want, got string
	}{
		{"UserID", want.UserID, got.UserID},
		{"EntryID", string(want.EntryID), string(got.EntryID)},
		{"TransactionDate", want.TransactionDate.String(), got.TransactionDate.String()},
		{"DueDate", dateStr(want.DueDate), dateStr(got.DueDate)},
		{"PaymentDate", dateStr(want.PaymentDate), dateStr(got.PaymentDate)},
		{"Category", want.Category, got.Category},
		{"Description", want.Description, got.Description},
		{"Supplier", want.Supplier, got.Supplier},
		{"Type", string(want.Type), string(got.Type)},
		{"PaymentStatus", string(want.PaymentStatus), string(got.PaymentStatus)},
		{"Source", string(want.Source), string(got.Source)},
		{"Origin", string(want.Origin), string(got.Origin)},
		{"CreatedAt", want.CreatedAt.UTC().Format(time.RFC3339), got.CreatedAt.UTC().Format(time.RFC3339)},
		{"UpdatedAt", want.UpdatedAt.UTC().Format(time.RFC3339), got.UpdatedAt.UTC().Format(time.RFC3339)},
		{"RecurrenceID", want.RecurrenceID, got.RecurrenceID},
	}
	for _, c := range checks {
		if c.want != c.got {
			return c.field + " = " + c.got + ", want " + c.want
		}
	}
	if want.Amount != got.Amount {
		return "Amount differs"
	}
	return ""
}
