// Checks the real doorReducer: a door is never open and locked at once.
import { type Door, doorReducer } from './door.js'

let door: Door = { locked: true, open: false }

export const press = (action: 'lock' | 'unlock' | 'open' | 'close') => {
  door = doorReducer(door, action)
}

export const neverOpenAndLocked = () => !(door.open && door.locked)
