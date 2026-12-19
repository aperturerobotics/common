// A rule the real doorReducer breaks: unlocking then opening opens the door.
import { type Door, doorReducer } from './door.js'

let door: Door = { locked: true, open: false }

export const press = (action: 'lock' | 'unlock' | 'open' | 'close') => {
  door = doorReducer(door, action)
}

export const staysShut = () => !door.open
