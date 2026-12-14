package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

type card struct {
	Text string `json:"text"`
}

type cards struct {
	Date   string `json:"date"`
	Header string `json:"header"`
	Cards  []card `json:"cards"`
}

var cardHeader = regexp.MustCompile(`\n## (?:📌\s*)?\d+\.\s*`)
var answer = regexp.MustCompile(`✅\s*/\s*❌`)
var divider = regexp.MustCompile(`\n+---\s*$`)

const limitTG = 4096

func splitBrief(day, md string) cards {
	head, rest, _ := strings.Cut(strings.ReplaceAll(md, "\r\n", "\n"), "\n---\n")
	doc := cards{Date: day, Header: strings.TrimSpace(head)}
	for _, block := range cardHeader.Split(rest, -1) {
		if !strings.Contains(block, "✅") {
			continue
		}
		if loc := answer.FindStringIndex(block); loc != nil {
			block = block[:loc[1]]
		}
		doc.Cards = append(doc.Cards, card{Text: strings.TrimSpace(divider.ReplaceAllString(strings.TrimSpace(block), ""))})
	}
	return doc
}

func longCards(rows []card) []int {
	var indices []int
	for i, c := range rows {
		if utf8.RuneCountInString(c.Text) > limitTG {
			indices = append(indices, i+1)
		}
	}
	return indices
}

func buildCards(day string) error {
	src := briefFile(day)
	if !exists(local, src) {
		return fmt.Errorf("нет разбора %s — собирать не из чего", src)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	doc := splitBrief(day, string(data))
	if len(doc.Cards) == 0 {
		return fmt.Errorf("в digest_%s.md не нашлось ни одной карточки (ищем блоки с ✅)", day)
	}
	path := cardsFile(day)
	if err = save(path, doc); err != nil {
		return err
	}
	fmt.Printf("%s: карточек %d\n", path, len(doc.Cards))
	for _, n := range longCards(doc.Cards) {
		fmt.Printf("  ⚠️ карточка %d: %d символов при лимите %d — не доставится\n", n, utf8.RuneCountInString(doc.Cards[n-1].Text), limitTG)
	}
	return nil
}
