// A refinement the real doorReducer breaks: Shut.tla says the door never
// opens, and unlocking then opening opens it.
import { type Door, doorReducer } from './door.js'

let door: Door = { locked: true, open: false }

export const press = (action: 'lock' | 'unlock' | 'open' | 'close') => {
  door = doorReducer(door, action)
}

/** @refines ./Shut.tla */
export const refinesShut = () => ({ open: door.open })
