// The works the mock library is built from. Only freely shareable films and
// series; overviews are our own words, cast names are invented.

export type CatalogEpisode = { name: string; overview: string; runtime: number };

export type CatalogEntry = {
  providerId: number;
  kind: "movie" | "show";
  title: string;
  year: number;
  overview: string;
  runtime: number;
  genres: string[];
  rating: number;
  cast: [string, string][];
  /** Shows: episodes per season, in order. */
  seasons?: CatalogEpisode[][];
};

const cast = (...pairs: [string, string][]) => pairs;

export const catalog: CatalogEntry[] = [
  {
    providerId: 10378, kind: "movie", title: "Big Buck Bunny", year: 2008, runtime: 10, rating: 6.4,
    genres: ["Animation", "Comedy", "Family"],
    overview: "A gentle giant of a rabbit finally loses patience with three rodents who make a sport of ruining his morning in the meadow.",
    cast: cast(["Ilse Marrow", "Bunny"], ["Teo Varga", "Frank"], ["Nina Holt", "Rinky"], ["Paul Arden", "Gimera"]),
  },
  {
    providerId: 45745, kind: "movie", title: "Sintel", year: 2010, runtime: 15, rating: 7.4,
    genres: ["Animation", "Fantasy", "Adventure"],
    overview: "A young woman crosses frozen mountains and burning deserts in search of the small dragon she once nursed back to health.",
    cast: cast(["Hanne Rietveld", "Sintel"], ["Tom Ashby", "Shaman"], ["Lio Brandt", "Scales"]),
  },
  {
    providerId: 133701, kind: "movie", title: "Tears of Steel", year: 2012, runtime: 12, rating: 6.0,
    genres: ["Science Fiction", "Action"],
    overview: "In a future Amsterdam, a band of soldiers and scientists restage one moment from the past to stop the machines it set loose.",
    cast: cast(["Derk Molen", "Thom"], ["Sara Quist", "Celia"], ["Rogier Laan", "Barley"], ["Jody Kerr", "Captain"]),
  },
  {
    providerId: 9761, kind: "movie", title: "Elephants Dream", year: 2006, runtime: 11, rating: 5.9,
    genres: ["Animation", "Science Fiction"],
    overview: "Two men wander through an endless machine of wires and doors, and only one of them is sure it exists.",
    cast: cast(["Cas Jensen", "Proog"], ["Tim Ruel", "Emo"]),
  },
  {
    providerId: 358332, kind: "movie", title: "Cosmos Laundromat", year: 2015, runtime: 12, rating: 7.0,
    genres: ["Animation", "Fantasy", "Comedy"],
    overview: "A sheep who has had enough of island life meets a smooth salesman offering him every life he could ever want.",
    cast: cast(["Pierre Lune", "Franck"], ["Reza Amini", "Victor"]),
  },
  {
    providerId: 593643, kind: "movie", title: "Spring", year: 2019, runtime: 8, rating: 7.1,
    genres: ["Animation", "Fantasy"],
    overview: "A shepherd girl and her dog face ancient forest spirits so that the seasons can keep turning.",
    cast: cast(["Mila Ostrova", "Spring"]),
  },
  {
    providerId: 1009311, kind: "movie", title: "Charge", year: 2022, runtime: 4, rating: 6.8,
    genres: ["Animation", "Action", "Science Fiction"],
    overview: "A lone scavenger breaks into a guarded energy plant for the one part that keeps him running another day.",
    cast: cast(["Arno Velde", "Scavenger"]),
  },
  {
    providerId: 853405, kind: "movie", title: "Sprite Fright", year: 2021, runtime: 10, rating: 6.9,
    genres: ["Animation", "Horror", "Comedy"],
    overview: "Teenagers on a weekend trip into the woods discover that the adorable mushroom folk have a very dark side.",
    cast: cast(["Edie Croft", "Ellie"], ["Joel Barnaby", "Rex"], ["Kit Moreno", "Victoria"], ["Owen Pike", "Phil"]),
  },
  {
    providerId: 457232, kind: "movie", title: "Agent 327: Operation Barbershop", year: 2017, runtime: 4, rating: 7.3,
    genres: ["Animation", "Action", "Comedy"],
    overview: "A secret agent walks into a quiet barbershop on a routine errand and finds he is the one being shaved.",
    cast: cast(["Henk Dorrestein", "Agent 327"], ["Marta Velz", "Boris"]),
  },
  {
    providerId: 742001, kind: "movie", title: "Coffee Run", year: 2020, runtime: 3, rating: 6.5,
    genres: ["Animation", "Comedy"],
    overview: "One cup too many sends a tired student on a dizzy sprint through her own memories.",
    cast: cast(["Ruth Calder", "Student"]),
  },
  {
    providerId: 653, kind: "movie", title: "Nosferatu", year: 1922, runtime: 94, rating: 7.8,
    genres: ["Horror", "Fantasy"],
    overview: "An estate agent travels to a remote castle to close a sale and brings its owner's shadow home with him.",
    cast: cast(["Emil Kraus", "Count Orlok"], ["Gustav Wendt", "Hutter"], ["Greta Lind", "Ellen"]),
  },
  {
    providerId: 961, kind: "movie", title: "The General", year: 1926, runtime: 78, rating: 8.1,
    genres: ["Comedy", "Action", "Adventure"],
    overview: "A train engineer chases his stolen locomotive across enemy lines, single-handed and mostly on foot.",
    cast: cast(["Buster Hale", "Johnnie Gray"], ["Marion Teague", "Annabelle Lee"]),
  },
  {
    providerId: 3085, kind: "movie", title: "His Girl Friday", year: 1940, runtime: 92, rating: 7.8,
    genres: ["Comedy", "Romance"],
    overview: "A newspaper editor will try anything to keep his best reporter, who is also his former wife, from leaving the paper.",
    cast: cast(["Carl Grant", "Walter Burns"], ["Rosa Russo", "Hildy Johnson"], ["Ralph Bell", "Bruce Baldwin"]),
  },
  {
    providerId: 10331, kind: "movie", title: "Night of the Living Dead", year: 1968, runtime: 96, rating: 7.8,
    genres: ["Horror", "Thriller"],
    overview: "Strangers barricade themselves in a farmhouse as the dead begin to walk across the Pennsylvania countryside.",
    cast: cast(["Duane Jonas", "Ben"], ["Judith Ober", "Barbra"], ["Karl Hard", "Harry"], ["Marilyn Ray", "Helen"]),
  },
  {
    providerId: 39540, kind: "show", title: "Pioneer One", year: 2010, runtime: 36, rating: 7.1,
    genres: ["Drama", "Science Fiction", "Mystery"],
    overview: "An object falls from orbit over Montana, and the agents sent to contain it find a survivor no briefing prepared them for.",
    cast: cast(["James Ridley", "Tom Taylor"], ["Jack Holt", "Yuri Petrov"], ["Alex Grand", "Matthew Taylor"], ["Laura Sand", "Sarah Marshall"]),
    seasons: [
      [
        { name: "Earthfall", overview: "Debris lights up the sky over Montana and a federal team arrives before dawn.", runtime: 35 },
        { name: "The Man from Orbit", overview: "The capsule's lone occupant speaks only Russian and refuses to explain where he has been.", runtime: 36 },
        { name: "Sweet Water", overview: "A doctor finds something in the visitor's blood that should not be possible.", runtime: 36 },
        { name: "Alone in the Dark", overview: "Washington wants answers, and the agents start to disagree about who they serve.", runtime: 34 },
        { name: "Sign Language", overview: "An old radio log points to a mission that was never made public.", runtime: 38 },
        { name: "War Games", overview: "The visitor is moved under guard, and someone tries to stop the convoy.", runtime: 41 },
      ],
      [
        { name: "Open Sky", overview: "Months later, the team regroups around a new signal from the same orbit.", runtime: 37 },
        { name: "Cold Front", overview: "A storm strands the agents at a weather station with an unwelcome guest.", runtime: 36 },
        { name: "Ground Control", overview: "Old mission records surface, and they do not match anyone's story.", runtime: 38 },
        { name: "Return", overview: "The visitor makes a choice that changes what the team is protecting.", runtime: 44 },
      ],
    ],
  },
  {
    providerId: 61227, kind: "show", title: "Caminandes", year: 2013, runtime: 3, rating: 7.2,
    genres: ["Animation", "Comedy", "Family"],
    overview: "A stubborn llama in Patagonia keeps finding new ways to get what is on the other side of the fence.",
    cast: cast(["Pablo Ruiz", "Koro"], ["Ana Paz", "Oti"]),
    seasons: [
      [
        { name: "Llama Drama", overview: "A road and a fence stand between Koro and the greener grass.", runtime: 2 },
        { name: "Gran Dillama", overview: "Koro tries his luck with a fence that bites back.", runtime: 3 },
        { name: "Llamigos", overview: "Winter is coming, and a penguin has the last berries.", runtime: 3 },
      ],
    ],
  },
  // Entries that only show up as candidates when fixing a match.
  {
    providerId: 77001, kind: "movie", title: "Sintel: The Making Of", year: 2011, runtime: 25, rating: 6.1,
    genres: ["Documentary"], cast: [],
    overview: "The open movie team shows how a small studio made a dragon story on free software.",
  },
  {
    providerId: 77002, kind: "movie", title: "Glass Half", year: 2015, runtime: 3, rating: 6.2,
    genres: ["Animation", "Comedy"], cast: [],
    overview: "Two art critics in a gallery cannot agree on anything, least of all what they are looking at.",
  },
  {
    providerId: 77003, kind: "movie", title: "Wing It!", year: 2023, runtime: 4, rating: 6.6,
    genres: ["Animation", "Comedy"], cast: [],
    overview: "A cat and a dog build a rocket from farmyard scrap, with predictable results.",
  },
  {
    providerId: 77004, kind: "movie", title: "Hero", year: 2018, runtime: 4, rating: 6.4,
    genres: ["Animation", "Fantasy"], cast: [],
    overview: "A short duel between a wizard girl and her rival, built to show off a new drawing tool.",
  },
];
