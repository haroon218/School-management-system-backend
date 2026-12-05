//go:build integration

package app

import (
	"testing"

	"github.com/google/uuid"
)

type bookDTO struct {
	ID        uuid.UUID
	ISBN      *string
	Title     string
	Authors   []string
	Copies    int
	Available int
	CopyList  []struct {
		ID          uuid.UUID
		AccessionNo string `json:"accession_no"`
		Status      string
		Rack        *string
	} `json:"copy_list"`
}

func TestLibraryCatalog(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("lib-school", "owner@lib.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@lib.test", roles["teacher"].ID)
	parentTok, _ := a.inviteAndAccept(tok, "p@lib.test", roles["parent"].ID)

	book := func(extra map[string]any) map[string]any {
		m := map[string]any{"title": "Charlotte's Web", "authors": []string{" E. B.  White", "e. b. white"},
			"isbn": "978-0-06-440055-8", "category": "Fiction", "copies": map[string]any{"branch_id": branch, "count": 3, "rack": "F-2"}}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	expect(t, a.do("POST", "/library/books", teacherTok, book(nil), nil), 403, "teacher can't add")
	expect(t, a.do("POST", "/library/books", tok, book(map[string]any{"isbn": "978-0-06-440055-9"}), nil), 422, "bad isbn")
	var web bookDTO
	expect(t, a.do("POST", "/library/books", tok, book(nil), &web), 201, "book")
	if web.Copies != 3 || web.Available != 3 || len(web.CopyList) != 3 || web.CopyList[0].AccessionNo != "ACC-00001" ||
		len(web.Authors) != 1 || web.Authors[0] != "E. B. White" || *web.ISBN != "9780064400558" {
		t.Fatalf("book: %+v", web)
	}
	expect(t, a.do("POST", "/library/books", tok, book(map[string]any{"title": "Dup"}), nil), 409, "duplicate isbn")
	var tables bookDTO
	expect(t, a.do("POST", "/library/books", tok, map[string]any{"title": "Maths Tables", "category": "Reference",
		"copies": map[string]any{"branch_id": branch, "accession_nos": []string{"R-1", "r-2"}}}, &tables), 201, "manual accession")
	expect(t, a.do("POST", "/library/books/"+tables.ID.String()+"/copies", tok, map[string]any{"branch_id": branch,
		"accession_nos": []string{"r-1"}}, nil), 409, "accession taken")
	expect(t, a.do("POST", "/library/books/"+tables.ID.String()+"/copies", tok, map[string]any{"branch_id": branch,
		"count": 2}, &tables), 201, "more copies")
	if tables.Copies != 4 || tables.CopyList[0].AccessionNo != "ACC-00004" {
		t.Fatalf("tables: %+v", tables)
	}

	// Search and browse.
	var list []bookDTO
	for q, want := range map[string]int{"charlote": 1, "white": 1, "9780064400558": 1, "acc-00002": 1, "R-2": 1, "": 2, "zzz": 0} {
		expect(t, a.do("GET", "/library/books?q="+q, teacherTok, nil, &list), 200, "search "+q)
		if len(list) != want {
			t.Fatalf("search %q: %d", q, len(list))
		}
	}
	expect(t, a.do("GET", "/library/books?category=Reference", tok, nil, &list), 200, "category")
	if len(list) != 1 || list[0].Copies != 4 {
		t.Fatalf("category: %+v", list)
	}
	var cats []string
	expect(t, a.do("GET", "/library/categories", tok, nil, &cats), 200, "categories")
	if len(cats) != 2 || cats[0] != "Fiction" {
		t.Fatalf("categories: %v", cats)
	}
	expect(t, a.do("GET", "/library/books", parentTok, nil, nil), 403, "parent")

	// Copies: scan, edit, status rules.
	var found struct {
		ID    uuid.UUID
		Title string
	}
	expect(t, a.do("GET", "/library/copies/lookup?code=acc-00001", teacherTok, nil, &found), 200, "lookup")
	if found.Title != "Charlotte's Web" {
		t.Fatalf("lookup: %+v", found)
	}
	expect(t, a.do("GET", "/library/copies/lookup?code=nope", teacherTok, nil, nil), 404, "lookup missing")
	c1 := web.CopyList[0].ID.String()
	expect(t, a.do("PUT", "/library/copies/"+c1, tok, map[string]any{"status": "issued"}, nil), 422, "can't issue here")
	expect(t, a.do("PUT", "/library/copies/"+c1, tok, map[string]any{"status": "damaged", "barcode": "BC1", "rack": "F-3"}, nil), 200, "damaged")
	expect(t, a.do("PUT", "/library/copies/"+web.CopyList[1].ID.String(), tok, map[string]any{"status": "available", "barcode": "BC1"}, nil), 409, "barcode taken")
	expect(t, a.do("GET", "/library/copies/lookup?code=BC1", tok, nil, &found), 200, "barcode lookup")
	expect(t, a.do("GET", "/library/books/"+web.ID.String(), teacherTok, nil, &web), 200, "book")
	if web.Copies != 3 || web.Available != 2 {
		t.Fatalf("after damage: %+v", web)
	}

	// Edit and delete.
	expect(t, a.do("PUT", "/library/books/"+web.ID.String(), tok, map[string]any{"title": "Charlotte’s Web",
		"authors": []string{"E. B. White"}, "isbn": "9780064400558", "publish_year": 1952}, &web), 200, "edit")
	expect(t, a.do("PUT", "/library/books/"+tables.ID.String(), tok, map[string]any{"title": "Maths Tables",
		"isbn": "9780064400558"}, nil), 409, "isbn of another book")
	expect(t, a.do("DELETE", "/library/books/"+tables.ID.String(), tok, nil, nil), 204, "delete")
	expect(t, a.do("GET", "/library/books/"+tables.ID.String(), tok, nil, nil), 404, "deleted")
	expect(t, a.do("GET", "/library/books", tok, nil, &list), 200, "list")
	if len(list) != 1 {
		t.Fatalf("after delete: %d", len(list))
	}
}
