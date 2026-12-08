<?php

function run(Order $order, User $user, SplObjectStorage $bag): void
{
    $order->save();
    $user->save();
    foreach ($bag as $work) {
        $work->save();
    }
}
