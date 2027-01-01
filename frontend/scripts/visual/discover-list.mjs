/* Where the public transcripts are, and what the capture scripts read off the list. */

export const EXPLORE_PATH = '/discover?view=transcripts'

/** The link in each row that opens its transcript. */
export const ROW_LINK = '.cex-discover tbody a[href^="/transcripts/"]'
/** The line that says how many transcripts there are. */
export const ROW_COUNT = '.cex-discover-pages > span'
export const PUBLISHER_LINK = '.cex-discover tbody .cex-who a'
export const SEARCH_BOX = '.cex-discover-search input'
/** The collectives a search also found. */
export const COLLECTIVE_LINK = '.on-found a'
