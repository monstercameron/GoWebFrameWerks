package rx_test

import (
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleView() {
	type book struct{ Title, Author string }
	item := rx.New(book{Title: "Dune", Author: "Herbert"})

	author := rx.View(item.Get, func(b book) string { return b.Author })
	fmt.Println(author(rx.Untracked()))

	item.Set(book{Title: "Emma", Author: "Austen"})
	fmt.Println(author(rx.Untracked()))
	// Output:
	// Herbert
	// Austen
}

func ExampleEq() {
	status := rx.New("draft")
	published := rx.Eq(status.Get, "published")
	fmt.Println(published(rx.Untracked()))

	status.Set("published")
	fmt.Println(published(rx.Untracked()))
	// Output:
	// false
	// true
}

func ExampleChoose() {
	fav := rx.New(false)
	star := rx.Choose(fav.Get, "★", "☆")
	fmt.Println(star(rx.Untracked()))

	fav.Set(true)
	fmt.Println(star(rx.Untracked()))
	// Output:
	// ☆
	// ★
}
