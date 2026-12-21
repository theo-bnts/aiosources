export const matchingReasons: Record<string, string> = {
  'manually reviewed': 'Title chosen in a manual review.',
  'invalid identification policy':
    'The identification policy configuration is invalid. Review identification settings.',
  'invalid or unsupported numbering range':
    'The season or episode numbering range in the release title cannot be verified safely.',
  'unverified season':
    'The season number could not be verified against the downloaded information.',
  'book information not ready':
    'Import book information before automatic book identification can finish.',
  'invalid Open Library identifier': 'The supplied Open Library identifier is invalid.',
  'verified Open Library identifier': 'The supplied Open Library identifier resolves to this work.',
  'insufficient bibliographic evidence':
    'The book title, author or ISBN does not establish a reliable correspondence. Review the book information.',
  'book collection requires review':
    'This release may contain several books. Review it before associating it with a single work.',
  'conflicting or invalid ISBN evidence':
    'Source ISBNs are invalid or disagree. Review the source information before choosing a book.',
  'multiple or incomplete book candidates':
    'Several books are plausible, or candidate discovery is incomplete. Choose the correct book.',
  'book title corroborated by bibliographic evidence':
    'The title and its bibliographic information agree.',
  'verified ISBN': 'A validated ISBN identifies an edition of this work.',
  'insufficient game evidence':
    'The title or platform does not establish a reliable correspondence. Review the game information.',
  'game collection requires review':
    'This release may contain several games. Review it before associating it with a single entry.',
  'multiple plausible games':
    'Several games are plausible. Check the title, year and platform; a match will not be forced.',
  'exact game alias with compatible evidence': 'The game title and supporting information agree.',
  'insufficient music evidence':
    'The artist, album or identifier does not establish a reliable correspondence. Review the music information.',
  'music information not ready':
    'Import music information before automatic music identification can finish.',
  'conflicting or invalid music identifier':
    'Source music identifiers are invalid or disagree. Review the source information before choosing a release.',
  'music collection requires review':
    'This release may contain several albums or compilations. Review it before associating it with a single release.',
  'too many music candidates':
    'Too many music releases matched this title. Narrow the source metadata or choose the release manually.',
  'multiple matching music releases':
    'Several music releases are plausible. Check the artist, album, year and identifiers.',
  'verified MusicBrainz ID': 'A validated MusicBrainz identifier resolves to this release.',
  'verified Discogs ID': 'A validated Discogs identifier resolves to this release.',
  'verified Wikidata ID': 'A validated Wikidata identifier resolves to this release.',
  'verified barcode': 'A validated barcode identifies this release.',
  'verified catalog number': 'A validated catalog number identifies this release.',
  'exact artist, album and year': 'Artist, album title and release year agree.',
  'exact artist and album': 'Artist and album title agree.',
  'similar album title with artist': 'A close album title is confirmed by its artist.',
  'insufficient software evidence':
    'The title, vendor or platform does not establish a reliable correspondence. Review the software information.',
  'software information not ready':
    'Import software information before automatic software identification can finish.',
  'conflicting or invalid software identifier':
    'Source software identifiers are invalid or disagree. Review the source information before choosing an entry.',
  'software bundle requires review':
    'This release may contain several software packages. Review it before associating it with a single entry.',
  'too many software candidates':
    'Too many software entries matched this title. Narrow the source metadata or choose the entry manually.',
  'multiple matching software entries':
    'Several software entries are plausible. Check the title, vendor and platform.',
  'verified software identifier': 'A validated software identifier resolves to this entry.',
  'verified WinGet identifier': 'A validated WinGet package identifier resolves to this entry.',
  'verified Homebrew Cask token': 'A validated Homebrew Cask token resolves to this entry.',
  'verified NVD CPE identifier': 'A validated NVD CPE identifier resolves to this entry.',
  'exact software title with corroborated metadata':
    'The software title and supporting metadata agree.',
  'exact software title, vendor and platform': 'Software title, vendor and platform agree.',
  'exact software title and vendor': 'Software title and vendor agree.',
  'exact software title and platform': 'Software title and platform agree.',
  'exact software title': 'The software title matches this entry exactly.',
  'similar software title': 'A close software title matches this entry.',
  'reviewed source changed':
    'Source data changed after a manual review. Check and confirm the current identification.',
  'reviewed information unavailable':
    'The reviewed title is no longer available. Choose a current entry.',
  'multiple plausible works':
    'Several films or series are plausible. Check the title, year and source identifiers; a match will not be forced.',
  'no supported correspondence':
    'No reliable correspondence in the downloaded information. Update it, then check the source title, year and identifiers.',
  'source season conflict': 'The source season disagrees with the release title.',
  'source episode conflict': 'The source episode disagrees with the release title.',
  'media type conflict': 'The media type disagrees with the source.',
  'year conflict': 'The release year disagrees with the downloaded information.',
  'numbered title conflict': 'A number in the title disagrees with the candidate title.',
  'source ID conflict': 'Source identifiers disagree with the downloaded information.',
  'source ID unverified': 'The downloaded information cannot verify a source identifier.',
  'insufficient evidence':
    'The title alone is not enough to identify this release safely. Check its year and identifiers.',
  'awaiting identification':
    'New or changed information needs identification. Run Identify torrents or enable automatic identification.',
  'exact alias with compatible evidence': 'Title and supporting information agree.',
  'close alias corroborated by year and source ID':
    'A close title is confirmed by its year and source identifier.',
  'exact alias disambiguated by compatible source ID':
    'A source identifier distinguishes this title from other works with the same name.',
}
