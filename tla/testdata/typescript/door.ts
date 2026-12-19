// A door that opens only while unlocked: the code under test.
export interface Door {
  locked: boolean
  open: boolean
}

export function doorReducer(
  door: Door,
  action: 'lock' | 'unlock' | 'open' | 'close',
): Door {
  switch (action) {
    case 'lock':
      return door.open ? door : { ...door, locked: true }
    case 'unlock':
      return { ...door, locked: false }
    case 'open':
      return door.locked ? door : { ...door, open: true }
    case 'close':
      return { ...door, open: false }
  }
}
