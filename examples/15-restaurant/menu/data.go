package menu

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
)

func opt(id, name string, delta money.Amount) Option {
	return Option{ID: id, Name: text(name), Delta: delta}
}

func tags(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// it builds an item. flags: allergens ; diets ; groups, comma separated.
func it(id string, cat Category, name, desc string, price money.Amount, allergens, diets, groups string) Item {
	i := Item{ID: id, Cat: cat, Name: text(name), Desc: text(desc), Price: price, Station: Kitchen,
		Allergens: tags(allergens), Diets: tags(diets), Groups: tags(groups)}
	switch cat {
	case Starters:
		i.Course = 1
	case Mains, Sides:
		i.Course = 2
	case Desserts, Coffee:
		i.Course = 3
	case Wines, Beers, Cocktails:
		i.Station, i.Tax = Bar, TaxAlcohol
	case SoftDrinks:
		i.Station = Bar
	}
	if cat == Coffee {
		i.Station = Bar
	}
	return i
}

// Default returns the seeded menu used by the demo restaurant.
func Default() *Catalog {
	groups := []Group{
		{ID: "temp", Name: text("Cooking temperature|Punto de cocción|درجة الطهي"), Min: 1, Max: 1, Options: []Option{
			opt("rare", "Rare|Poco hecho|نصف نيء", 0), opt("mr", "Medium rare|Al punto menos|متوسط إلى نيء", 0),
			opt("med", "Medium|Al punto|متوسط", 0), opt("mw", "Medium well|Al punto más|متوسط إلى مطهو", 0), opt("well", "Well done|Muy hecho|مطهو جيداً", 0)}},
		{ID: "sauce", Name: text("Sauce|Salsa|الصلصة"), Min: 0, Max: 1, Options: []Option{
			opt("pepper", "Peppercorn|Pimienta|فلفل أسود", 200), opt("bearn", "Béarnaise|Bearnesa|بيرنيز", 200), opt("chimi", "Chimichurri|Chimichurri|تشيميتشوري", 150)}},
		{ID: "toppings", Name: text("Extra toppings|Extras|إضافات"), Min: 0, Max: 4, Options: []Option{
			opt("bacon", "Bacon|Beicon|لحم مقدد", 200), opt("cheese", "Cheddar|Cheddar|شيدر", 100), opt("avo", "Avocado|Aguacate|أفوكادو", 250), opt("egg", "Fried egg|Huevo frito|بيض مقلي", 150)}},
		{ID: "risotto", Name: text("Finish|Acabado|اللمسة الأخيرة"), Min: 0, Max: 2, Options: []Option{
			opt("truffle", "Black truffle|Trufa negra|كمأة سوداء", 400), opt("parm", "Aged parmesan|Parmesano curado|بارميزان معتق", 100)}},
		{ID: "protein", Name: text("Add protein|Añadir proteína|أضف بروتين"), Min: 0, Max: 2, Options: []Option{
			opt("chicken", "Grilled chicken|Pollo a la plancha|دجاج مشوي", 400), opt("anchovy", "Anchovies|Anchoas|أنشوجة", 200)}},
		{ID: "milk", Name: text("Milk|Leche|الحليب"), Min: 1, Max: 1, Options: []Option{
			opt("whole", "Whole|Entera|كامل الدسم", 0), opt("oat", "Oat|Avena|شوفان", 50), opt("almond", "Almond|Almendra|لوز", 50)}},
		{ID: "size", Name: text("Size|Tamaño|الحجم"), Min: 1, Max: 1, Options: []Option{
			opt("small", "0.3 l|0,3 l|0.3 لتر", 0), opt("large", "0.5 l|0,5 l|0.5 لتر", 200)}},
		{ID: "serve", Name: text("Serve|Servir|التقديم"), Min: 1, Max: 1, Options: []Option{
			opt("rocks", "On the rocks|Con hielo|مع الثلج", 0), opt("up", "Straight up|Sin hielo|بدون ثلج", 0)}},
	}
	items := []Item{
		it("burrata", Starters, "Burrata & heirloom tomato|Burrata y tomate de huerto|بوراتا مع طماطم", "Basil oil, grilled sourdough|Aceite de albahaca, pan de masa madre|زيت الريحان وخبز مشوي", 1500, "dairy,gluten", "V", ""),
		it("tartare", Starters, "Beef tartare|Tartar de ternera|تارتار لحم البقر", "Egg yolk, capers, shallot, rye crisps|Yema, alcaparras, chalota, tostas de centeno|صفار البيض والكبر والبصل", 1800, "egg,gluten", "", ""),
		it("soup", Starters, "Roasted tomato soup|Sopa de tomate asado|شوربة الطماطم المشوية", "Crème fraîche, basil|Crema fresca, albahaca|كريمة وريحان", 1000, "dairy", "V,GF", ""),
		it("calamari", Starters, "Crispy calamari|Calamares crujientes|كالاماري مقرمش", "Lemon aioli, smoked paprika|Alioli de limón, pimentón ahumado|أيولي الليمون", 1400, "shellfish,gluten,egg", "", ""),
		it("caesar", Starters, "Little gem Caesar|César de lechuguitas|سلطة سيزر", "Parmesan, sourdough croutons|Parmesano, picatostes|بارميزان وخبز محمص", 1300, "dairy,fish,egg,gluten", "", "protein"),
		it("ribeye", Mains, "Ribeye 300 g|Entrecot 300 g|ريب آي 300 غ", "Dry-aged, charred shallot, bone marrow butter|Madurado en seco, chalota asada|لحم معتق مع زبدة النخاع", 3800, "dairy", "GF", "temp,sauce"),
		it("salmon", Mains, "Pan-roasted salmon|Salmón a la sartén|سلمون محمر", "Fennel, new potatoes, dill cream|Hinojo, patatas nuevas, crema de eneldo|صلصة الشبت", 2800, "fish,dairy", "GF", ""),
		it("risotto", Mains, "Wild mushroom risotto|Risotto de setas|ريزوتو الفطر البري", "Carnaroli rice, thyme, mascarpone|Arroz carnaroli, tomillo, mascarpone|أرز كارناولي وزعتر", 2200, "dairy", "V,GF", "risotto"),
		it("burger", Mains, "House burger|Hamburguesa de la casa|برجر البيت", "Aged beef, brioche, pickles, house sauce|Ternera madurada, brioche, pepinillos|لحم معتق وخبز بريوش", 2100, "gluten,dairy,egg", "", "temp,toppings"),
		it("ragu", Mains, "Tagliatelle al ragù|Tagliatelle al ragú|تالياتيلي بالراغو", "Slow-cooked beef and pork, parmesan|Ternera y cerdo cocinados lentamente|لحم بطيء الطهي وبارميزان", 2200, "gluten,egg,dairy", "", ""),
		it("chicken", Mains, "Roast chicken|Pollo asado|دجاج مشوي", "Half bird, lemon thyme jus, garlic|Medio pollo, jugo de tomillo y limón|نصف دجاجة مع صلصة الليمون", 2400, "", "GF", ""),
		it("lamb", Mains, "Slow lamb shoulder|Paletilla de cordero|كتف خروف", "Braised eight hours, harissa, couscous|Estofada ocho horas, harissa, cuscús|مطهو ثماني ساعات مع هريسة", 3200, "gluten", "", ""),
		it("cauli", Mains, "Cauliflower steak|Coliflor asada|ستيك القرنبيط", "Tahini, pomegranate, toasted almonds|Tahini, granada, almendras|طحينة ورمان ولوز", 2000, "nuts,sesame", "VG,GF", ""),
		it("tiramisu", Desserts, "Tiramisu|Tiramisú|تيراميسو", "Espresso, mascarpone, cocoa|Espresso, mascarpone, cacao|إسبريسو ومسكربوني", 1000, "dairy,egg,gluten", "V", ""),
		it("brulee", Desserts, "Vanilla crème brûlée|Crema catalana de vainilla|كريم بروليه", "Tahitian vanilla, shortbread|Vainilla de Tahití, mantecado|فانيلا وبسكويت", 1000, "dairy,egg", "V,GF", ""),
		it("fondant", Desserts, "Chocolate fondant|Fondant de chocolate|فوندان الشوكولاتة", "Warm centre, salted caramel ice cream|Corazón fundido, helado de caramelo|قلب دافئ وآيس كريم كراميل", 1100, "dairy,egg,gluten", "V", ""),
		it("sorbet", Desserts, "Seasonal sorbet|Sorbete de temporada|سوربيه الموسم", "Three scoops, fruit of the day|Tres bolas, fruta del día|ثلاث كرات من فاكهة اليوم", 800, "", "VG,GF", ""),
		it("fries", Sides, "Skin-on fries|Patatas fritas|بطاطس مقلية", "Sea salt, rosemary|Sal marina, romero|ملح البحر وإكليل الجبل", 600, "", "VG,GF", ""),
		it("greens", Sides, "Charred greens|Verduras a la brasa|خضار مشوية", "Broccolini, chilli, lemon|Brócoli, guindilla, limón|بروكولي وفلفل وليمون", 650, "", "VG,GF", ""),
		it("mash", Sides, "Buttered mash|Puré de patata|بطاطس مهروسة", "Cultured butter, chives|Mantequilla, cebollino|زبدة وثوم معمر", 600, "dairy", "V,GF", ""),
		it("sidesalad", Sides, "Green salad|Ensalada verde|سلطة خضراء", "Mustard vinaigrette|Vinagreta de mostaza|صلصة الخردل", 550, "", "VG,GF", ""),
		it("red", Wines, "House red, glass|Tinto de la casa, copa|نبيذ أحمر، كأس", "Tempranillo, Rioja|Tempranillo, Rioja|تمبرانيو ريوخا", 1100, "sulphites", "VG", ""),
		it("white", Wines, "House white, glass|Blanco de la casa, copa|نبيذ أبيض، كأس", "Albariño, Rías Baixas|Albariño, Rías Baixas|ألبارينيو", 1100, "sulphites", "VG", ""),
		it("rose", Wines, "Rosé, glass|Rosado, copa|نبيذ وردي، كأس", "Grenache, Provence|Garnacha, Provenza|غرناش من بروفانس", 1000, "sulphites", "VG", ""),
		it("prosecco", Wines, "Prosecco, glass|Prosecco, copa|بروسيكو، كأس", "Extra dry, Veneto|Extra seco, Véneto|جاف جداً من فينيتو", 1000, "sulphites", "VG", ""),
		it("redbottle", Wines, "House red, bottle|Tinto de la casa, botella|نبيذ أحمر، زجاجة", "Tempranillo, Rioja, 75 cl|Tempranillo, Rioja, 75 cl|75 سل", 4200, "sulphites", "VG", ""),
		it("lager", Beers, "Draught lager|Cerveza de barril|لاجر", "Crisp Pilsner, Czech hops|Pilsner ligera, lúpulo checo|بيلسنر منعش", 700, "gluten", "VG", "size"),
		it("ipa", Beers, "Hazy IPA|IPA turbia|آي بي إيه", "Citra, Mosaic, local brewery|Citra y Mosaic, cervecería local|مصنع محلي", 800, "gluten", "VG", "size"),
		it("stout", Beers, "Dry stout|Stout seca|ستاوت", "Roasted barley, coffee notes|Cebada tostada, notas de café|شعير محمص", 800, "gluten", "VG", "size"),
		it("nolo", Beers, "Alcohol-free lager|Cerveza sin alcohol|لاجر خالٍ من الكحول", "0.0 percent, bottle|0,0 por ciento, botella|0.0 بالمئة", 600, "gluten", "VG", ""),
		it("negroni", Cocktails, "Negroni|Negroni|نيغروني", "Gin, Campari, sweet vermouth|Ginebra, Campari, vermut rojo|جين وكامباري", 1400, "sulphites", "VG", "serve"),
		it("margarita", Cocktails, "Margarita|Margarita|مارغريتا", "Tequila, lime, agave, salt rim|Tequila, lima, agave, sal|تكيلا وليمون", 1300, "", "VG,GF", "serve"),
		it("oldfash", Cocktails, "Old fashioned|Old fashioned|أولد فاشند", "Bourbon, bitters, orange oil|Bourbon, amargo, aceite de naranja|بوربون ومرارة", 1500, "", "VG,GF", "serve"),
		it("espmart", Cocktails, "Espresso martini|Espresso martini|إسبريسو مارتيني", "Vodka, coffee liqueur, espresso|Vodka, licor de café, espresso|فودكا وقهوة", 1500, "", "VG,GF", ""),
		it("spritz", Cocktails, "Aperol spritz|Aperol spritz|أبيرول سبريتز", "Aperol, prosecco, soda|Aperol, prosecco, soda|أبيرول وبروسيكو", 1300, "sulphites", "VG,GF", ""),
		it("cola", SoftDrinks, "Cola|Cola|كولا", "Glass bottle, 33 cl|Botella de cristal, 33 cl|زجاجة 33 سل", 400, "", "VG,GF", ""),
		it("water", SoftDrinks, "Sparkling water|Agua con gas|مياه غازية", "75 cl bottle|Botella de 75 cl|زجاجة 75 سل", 500, "", "VG,GF", ""),
		it("lemonade", SoftDrinks, "Fresh lemonade|Limonada natural|ليمونادة طازجة", "Mint, lightly sweet|Menta, poco dulce|نعناع وحلاوة خفيفة", 450, "", "VG,GF", ""),
		it("oj", SoftDrinks, "Orange juice|Zumo de naranja|عصير برتقال", "Pressed to order|Exprimido al momento|معصور عند الطلب", 500, "", "VG,GF", ""),
		it("espresso", Coffee, "Espresso|Espresso|إسبريسو", "Double shot|Doble|جرعة مزدوجة", 350, "", "VG,GF", ""),
		it("cappu", Coffee, "Cappuccino|Capuchino|كابتشينو", "Single origin, microfoam|Café de origen, microespuma|قهوة مختصة", 450, "dairy", "V,GF", "milk"),
		it("flatwhite", Coffee, "Flat white|Flat white|فلات وايت", "Double ristretto, steamed milk|Doble ristretto, leche vaporizada|ريستريتو مزدوج", 450, "dairy", "V,GF", "milk"),
		it("tea", Coffee, "Pot of tea|Tetera de té|إبريق شاي", "Assam, jasmine or peppermint|Assam, jazmín o menta|أسام أو ياسمين أو نعناع", 400, "", "VG,GF", ""),
	}
	return newCatalog(items, groups)
}
